package treadmill

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"tinygo.org/x/bluetooth"

	"github.com/danotchuuy/stream-treadmill/internal/ftms"
)

// Found is a device seen during a scan.
type Found struct {
	Address string `json:"address"`
	Name    string `json:"name"`
	RSSI    int    `json:"rssi"`
	// Match is true when the device advertises the service we scanned for.
	Match bool `json:"match"`
}

// BLE wraps the host Bluetooth adapter. Devices must be seen in a scan
// before they can be connected to.
type BLE struct {
	mu      sync.Mutex
	enabled bool
	seen    map[string]bluetooth.Address
	scanMu  sync.Mutex
}

func NewBLE() *BLE { return &BLE{seen: map[string]bluetooth.Address{}} }

func (b *BLE) adapter() (*bluetooth.Adapter, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a := bluetooth.DefaultAdapter
	if !b.enabled {
		if err := a.Enable(); err != nil {
			return nil, fmt.Errorf("bluetooth is unavailable: %w", err)
		}
		b.enabled = true
	}
	return a, nil
}

// Scan looks for devices for the given duration, reporting each new one (and
// each one whose details improve) through onFound. service is the 16-bit
// service UUID that marks a device as a match.
func (b *BLE) Scan(service uint16, d time.Duration, onFound func(Found)) error {
	a, err := b.adapter()
	if err != nil {
		return err
	}
	if !b.scanMu.TryLock() {
		return errors.New("a scan is already running")
	}
	defer b.scanMu.Unlock()

	want := bluetooth.New16BitUUID(service)
	reported := map[string]Found{}
	timer := time.AfterFunc(d, func() { _ = a.StopScan() })
	defer timer.Stop()

	return a.Scan(func(_ *bluetooth.Adapter, r bluetooth.ScanResult) {
		f := Found{
			Address: r.Address.String(),
			Name:    r.LocalName(),
			RSSI:    int(r.RSSI),
			Match:   r.HasServiceUUID(want),
		}
		// Unnamed, non-matching devices are reported too: phones often
		// advertise without a name or service list, and the UI needs to
		// tell "nothing in range" apart from "nothing recognisable".
		prev, ok := reported[f.Address]
		if !ok && len(reported) >= 300 {
			return
		}
		if ok {
			// Advertisement and scan response arrive separately; keep the
			// best of both.
			if f.Name == "" {
				f.Name = prev.Name
			}
			f.Match = f.Match || prev.Match
			if f.Name == prev.Name && f.Match == prev.Match {
				return
			}
		}
		reported[f.Address] = f
		b.mu.Lock()
		b.seen[f.Address] = r.Address
		b.mu.Unlock()
		onFound(f)
	})
}

func (b *BLE) connect(address string) (bluetooth.Device, error) {
	a, err := b.adapter()
	if err != nil {
		return bluetooth.Device{}, err
	}
	b.mu.Lock()
	addr, ok := b.seen[address]
	b.mu.Unlock()
	if !ok {
		return bluetooth.Device{}, errors.New("device not found; scan again")
	}
	// The library's default of 10 s is too short for phones, which advertise
	// slowly (seconds apart) whenever the broadcasting app is not on screen.
	dev, err := a.Connect(addr, bluetooth.ConnectionParams{ConnectionTimeout: bluetooth.NewDuration(connectTimeout)})
	if err != nil {
		return dev, fmt.Errorf("could not connect (%w, waited up to %d s). Keep the device awake and nearby, "+
			"and make sure no other app, phone or PC is connected to it", err, int(connectTimeout.Seconds()))
	}
	return dev, nil
}

const connectTimeout = 30 * time.Second

func findChars(dev bluetooth.Device, service uint16) (map[uint16]bluetooth.DeviceCharacteristic, error) {
	svcs, err := dev.DiscoverServices([]bluetooth.UUID{bluetooth.New16BitUUID(service)})
	if err != nil || len(svcs) == 0 {
		return nil, fmt.Errorf("service 0x%04X not found on device", service)
	}
	chars, err := svcs[0].DiscoverCharacteristics(nil)
	if err != nil {
		return nil, err
	}
	out := map[uint16]bluetooth.DeviceCharacteristic{}
	for _, id := range []uint16{
		ftms.CharTreadmillData, ftms.CharSupportedSpeedRange, ftms.CharSupportedInclination,
		ftms.CharControlPoint, ftms.CharHeartRateMeasurement,
	} {
		want := bluetooth.New16BitUUID(id)
		for _, c := range chars {
			if c.UUID() == want {
				out[id] = c
			}
		}
	}
	return out, nil
}

// link watches a connection and reports when it drops.
type link struct {
	dev      bluetooth.Device
	stop     chan struct{}
	once     sync.Once
	onClosed func(error)
}

func newLink(dev bluetooth.Device, onClosed func(error)) *link {
	l := &link{dev: dev, stop: make(chan struct{}), onClosed: onClosed}
	go l.watch()
	return l
}

func (l *link) watch() {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-l.stop:
			return
		case <-t.C:
			if ok, err := l.dev.Connected(); err == nil && !ok {
				closed := false
				l.once.Do(func() { close(l.stop); closed = true })
				if closed && l.onClosed != nil {
					l.onClosed(errors.New("bluetooth connection lost"))
				}
				return
			}
		}
	}
}

func (l *link) Close() error {
	l.once.Do(func() { close(l.stop) })
	return l.dev.Disconnect()
}

type bleTreadmill struct {
	*link
	info    Info
	control bluetooth.DeviceCharacteristic
	cmdMu   sync.Mutex
	resp    chan ftms.Response
}

// ConnectTreadmill connects to an FTMS treadmill found by a previous scan and
// takes control of it.
func (b *BLE) ConnectTreadmill(address, name string, h Handlers) (Device, error) {
	dev, err := b.connect(address)
	if err != nil {
		return nil, err
	}
	chars, err := findChars(dev, ftms.ServiceFitnessMachine)
	if err != nil {
		_ = dev.Disconnect()
		return nil, fmt.Errorf("this device is not an FTMS treadmill: %w", err)
	}
	data, okData := chars[ftms.CharTreadmillData]
	control, okCtl := chars[ftms.CharControlPoint]
	if !okData || !okCtl {
		_ = dev.Disconnect()
		return nil, errors.New("this device does not expose FTMS treadmill data and control")
	}

	t := &bleTreadmill{info: Info{Name: name}, control: control, resp: make(chan ftms.Response, 4)}
	buf := make([]byte, 16)
	if c, ok := chars[ftms.CharSupportedSpeedRange]; ok {
		if n, err := c.Read(buf); err == nil {
			t.info.Speed, _ = ftms.ParseSpeedRange(buf[:n])
		}
	}
	if c, ok := chars[ftms.CharSupportedInclination]; ok {
		if n, err := c.Read(buf); err == nil {
			t.info.Incline, _ = ftms.ParseInclinationRange(buf[:n])
		}
	}

	err = control.EnableNotifications(func(p []byte) {
		if r, ok := ftms.ParseResponse(p); ok {
			select {
			case t.resp <- r:
			default:
			}
		}
	})
	if err == nil {
		err = data.EnableNotifications(func(p []byte) {
			d, err := ftms.ParseTreadmillData(p)
			if err != nil || h.OnSample == nil {
				return
			}
			h.OnSample(Sample{SpeedKmh: d.SpeedKmh, InclinePct: d.InclinePct, DistanceM: d.DistanceM, HeartRate: d.HeartRate})
		})
	}
	if err == nil {
		err = t.command(ftms.RequestControl())
	}
	if err != nil {
		_ = dev.Disconnect()
		return nil, fmt.Errorf("could not take control of the treadmill: %w", err)
	}
	t.link = newLink(dev, h.OnClosed)
	return t, nil
}

// command writes one control point command and waits for its indication.
func (t *bleTreadmill) command(p []byte) error {
	t.cmdMu.Lock()
	defer t.cmdMu.Unlock()
	for len(t.resp) > 0 {
		<-t.resp
	}
	if _, err := t.control.Write(p); err != nil {
		return err
	}
	timeout := time.After(3 * time.Second)
	for {
		select {
		case r := <-t.resp:
			if r.RequestOp == p[0] {
				return r.Err()
			}
		case <-timeout:
			return errors.New("treadmill did not answer the command")
		}
	}
}

func (t *bleTreadmill) Info() Info { return t.info }

func (t *bleTreadmill) SetSpeed(kmh float64) error {
	return t.command(ftms.SetTargetSpeed(kmh))
}

func (t *bleTreadmill) SetIncline(pct float64) error {
	return t.command(ftms.SetTargetInclination(pct))
}

// ConnectHeartRate connects to a standard BLE heart rate monitor.
func (b *BLE) ConnectHeartRate(address string, onHR func(int), onClosed func(error)) (io.Closer, error) {
	dev, err := b.connect(address)
	if err != nil {
		return nil, err
	}
	chars, err := findChars(dev, ftms.ServiceHeartRate)
	if err == nil {
		c, ok := chars[ftms.CharHeartRateMeasurement]
		if !ok {
			err = errors.New("heart rate measurement not available")
		} else {
			err = c.EnableNotifications(func(p []byte) {
				if bpm, err := ftms.ParseHeartRate(p); err == nil {
					onHR(bpm)
				}
			})
		}
	}
	if err != nil {
		_ = dev.Disconnect()
		return nil, fmt.Errorf("this device is not a heart rate monitor: %w", err)
	}
	return newLink(dev, onClosed), nil
}
