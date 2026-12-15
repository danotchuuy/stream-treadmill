package treadmill

import (
	"errors"
	"fmt"
	"io"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"tinygo.org/x/bluetooth"

	"github.com/danotchuuy/stream-treadmill/internal/diag"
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
		err := a.Enable()
		diag.Printf("ble: enable adapter: %v", errText(err))
		if err != nil {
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

	diag.Printf("ble: scan start, %s, looking for service %s", d, want)
	packets := 0
	defer func() {
		diag.Printf("ble: scan end: %d advertisements from %d devices", packets, len(reported))
	}()
	return scanErr(a.Scan(func(_ *bluetooth.Adapter, r bluetooth.ScanResult) {
		packets++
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
		diag.Printf("ble: seen %s (%s) rssi=%d name=%q match=%v services=%v",
			f.Address, addressKind(r.Address), f.RSSI, f.Name, f.Match, r.ServiceUUIDs())
		onFound(f)
	}))
}

func scanErr(err error) error {
	if err != nil {
		diag.Printf("ble: scan failed: %v", err)
	}
	return err
}

func errText(err error) string {
	if err == nil {
		return "ok"
	}
	return "ERROR " + err.Error()
}

// addressKind describes what the top two bits of an address suggest.
func addressKind(a bluetooth.Address) string {
	switch a.MAC[5] >> 6 { // MAC is stored least significant byte first
	case 0b01:
		return "random-resolvable or public"
	case 0b11:
		return "random-static or public"
	}
	return "public or random-non-resolvable"
}

// connect links to a device seen by an earlier scan. The returned release
// function must be called once the caller has finished setting the device up.
//
// A scan is kept running from before the connection attempt until release:
// on Windows a connection to a phone or watch came up in a fraction of a
// second while a scan was active and timed out without one. Scanning first
// also shows whether the device is still advertising at all.
//
// With byName set (reconnecting to a remembered device) the device does not
// need to have been scanned first, and one advertising under the remembered
// name is accepted when the address has changed: phones rotate their
// Bluetooth address every few minutes.
func (b *BLE) connect(address, name string, byName bool) (bluetooth.Device, func(), error) {
	none := bluetooth.Device{}
	a, err := b.adapter()
	if err != nil {
		return none, nil, err
	}
	b.mu.Lock()
	addr, ok := b.seen[address]
	b.mu.Unlock()
	if !ok && !byName {
		diag.Printf("ble: connect %s: not in scan results", address)
		return none, nil, errors.New("device not found; scan again")
	}
	var found sync.Mutex // guards addr once the scan below is running

	// Take over the scanner, ending a scan the user started if need be.
	if !b.scanMu.TryLock() {
		diag.Printf("ble: stopping the running scan before connecting: %s", errText(a.StopScan()))
		b.scanMu.Lock()
	}
	seen := make(chan struct{})
	scanDone := make(chan error, 1)
	var adverts atomic.Int32
	go func() {
		scanDone <- a.Scan(func(_ *bluetooth.Adapter, r bluetooth.ScanResult) {
			sameAddress := r.Address.String() == address
			if !sameAddress && !(byName && name != "" && r.LocalName() == name) {
				return
			}
			if n := adverts.Add(1); n == 1 {
				diag.Printf("ble: connect %s: device is advertising as %s (name match only: %v), rssi=%d",
					address, r.Address.String(), !sameAddress, r.RSSI)
				found.Lock()
				addr = r.Address
				found.Unlock()
				close(seen)
			}
		})
	}()
	var once sync.Once
	release := func() {
		once.Do(func() {
			// StopScan fails until the scan has really started, so repeat it.
			for i := 0; i < 50; i++ {
				_ = a.StopScan()
				select {
				case err := <-scanDone:
					diag.Printf("ble: connect %s: scan stopped (%s), %d advertisements from the device meanwhile",
						address, errText(err), adverts.Load())
					b.scanMu.Unlock()
					return
				case <-time.After(200 * time.Millisecond):
				}
			}
			diag.Printf("ble: connect %s: scan did not stop", address)
			b.scanMu.Unlock()
		})
	}

	select {
	case <-seen:
	case err := <-scanDone:
		scanDone <- err
		diag.Printf("ble: connect %s: scan ended early: %s", address, errText(err))
		if !ok { // never scanned, so there is no address to fall back on
			release()
			return none, nil, fmt.Errorf("could not scan for the device: %s", errText(err))
		}
	case <-time.After(10 * time.Second):
		diag.Printf("ble: connect %s: no advertisement from the device in 10 s", address)
		release()
		return none, nil, errors.New("the device has stopped broadcasting. Wake it, keep its app on screen, " +
			"then scan and connect again")
	}

	found.Lock()
	target := addr
	found.Unlock()
	var dev bluetooth.Device
	for i, try := range connectAttempts(target) {
		start := time.Now()
		// The library's default of 10 s is too short for phones, which
		// advertise slowly whenever the broadcasting app is not on screen.
		dev, err = a.Connect(try, bluetooth.ConnectionParams{ConnectionTimeout: bluetooth.NewDuration(attemptTimeout)})
		diag.Printf("ble: connect %s attempt %d (as random=%v, bits say %s): %s after %s",
			address, i+1, try.IsRandom(), addressKind(try), errText(err), time.Since(start).Round(time.Millisecond))
		if err == nil {
			return dev, release, nil
		}
	}
	release()
	return none, nil, fmt.Errorf("could not connect (%w). Keep the device awake and nearby, "+
		"and make sure no other app, phone or PC is connected to it", err)
}

const attemptTimeout = 15 * time.Second

// connectAttempts returns the address variants to try, most likely first.
//
// Windows must be told whether an address is public or random, and a scan
// does not say which it is. Phones and watches use random addresses, which
// have 01 or 11 in the top two bits; treadmills usually have public ones,
// which can have any bits. So guess from the bits and fall back to the other.
func connectAttempts(addr bluetooth.Address) []bluetooth.Address {
	if runtime.GOOS != "windows" {
		return []bluetooth.Address{addr}
	}
	top := addr.MAC[5] >> 6 // MAC is stored least significant byte first
	random, public := addr, addr
	random.SetRandom(true)
	public.SetRandom(false)
	if top == 0b01 || top == 0b11 {
		return []bluetooth.Address{random, public}
	}
	return []bluetooth.Address{public, random}
}

// findChars discovers a service and returns its characteristics among ids,
// or among the FTMS and heart rate ones when no ids are given.
func findChars(dev bluetooth.Device, service uint16, ids ...uint16) (map[uint16]bluetooth.DeviceCharacteristic, error) {
	if len(ids) == 0 {
		ids = []uint16{
			ftms.CharTreadmillData, ftms.CharSupportedSpeedRange, ftms.CharSupportedInclination,
			ftms.CharControlPoint, ftms.CharHeartRateMeasurement,
		}
	}
	// Discover everything rather than just the wanted service, so the log
	// shows what the device really offers when the wanted one is missing.
	var svcs []bluetooth.DeviceService
	var err error
	for attempt := 1; attempt <= 2; attempt++ {
		start := time.Now()
		diag.Printf("ble: discover services attempt %d, link %s", attempt, linkText(dev))
		svcs, err = dev.DiscoverServices(nil)
		diag.Printf("ble: discover services attempt %d: %s, found %d after %s, link %s",
			attempt, errText(err), len(svcs), time.Since(start).Round(time.Millisecond), linkText(dev))
		if err == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if err != nil {
		return nil, fmt.Errorf("could not read the device's services: %w", err)
	}
	want := bluetooth.New16BitUUID(service)
	var svc *bluetooth.DeviceService
	for i := range svcs {
		diag.Printf("ble:   service %s", svcs[i].UUID())
		if svcs[i].UUID() == want {
			svc = &svcs[i]
		}
	}
	if svc == nil {
		return nil, fmt.Errorf("service 0x%04X not found on device", service)
	}
	chars, err := svc.DiscoverCharacteristics(nil)
	diag.Printf("ble: discover characteristics of %s: %s, found %d", want, errText(err), len(chars))
	if err != nil {
		return nil, err
	}
	for _, c := range chars {
		diag.Printf("ble:   characteristic %s", c.UUID())
	}
	out := map[uint16]bluetooth.DeviceCharacteristic{}
	for _, id := range ids {
		want := bluetooth.New16BitUUID(id)
		for _, c := range chars {
			if c.UUID() == want {
				out[id] = c
			}
		}
	}
	return out, nil
}

// linkText reports whether the operating system considers the device connected.
func linkText(dev bluetooth.Device) string {
	ok, err := dev.Connected()
	switch {
	case err != nil:
		return "unknown (" + err.Error() + ")"
	case ok:
		return "up"
	}
	return "DOWN"
}

// rawLogger logs the first few packets of a notification stream in hex, which
// is enough to check the decoding without flooding the log.
func rawLogger(label string) func([]byte) {
	var n atomic.Int32
	return func(p []byte) {
		if c := n.Add(1); c <= 5 {
			diag.Printf("ble: %s packet %d: % x", label, c, p)
		}
	}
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
					diag.Printf("ble: link lost")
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
func (b *BLE) ConnectTreadmill(address, name string, reconnect bool, h Handlers) (Device, error) {
	dev, release, err := b.connect(address, name, reconnect)
	if err != nil {
		return nil, err
	}
	defer release() // keep scanning until the device is fully set up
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
		n, err := c.Read(buf)
		diag.Printf("ble: read speed range: %s, % x", errText(err), buf[:max(n, 0)])
		if err == nil {
			t.info.Speed, _ = ftms.ParseSpeedRange(buf[:n])
		}
	}
	if c, ok := chars[ftms.CharSupportedInclination]; ok {
		n, err := c.Read(buf)
		diag.Printf("ble: read incline range: %s, % x", errText(err), buf[:max(n, 0)])
		if err == nil {
			t.info.Incline, _ = ftms.ParseInclinationRange(buf[:n])
		}
	}

	logData, logCtl := rawLogger("treadmill data"), rawLogger("control point")
	err = control.EnableNotifications(func(p []byte) {
		logCtl(p)
		if r, ok := ftms.ParseResponse(p); ok {
			select {
			case t.resp <- r:
			default:
			}
		}
	})
	diag.Printf("ble: subscribe control point: %s", errText(err))
	if err == nil {
		err = data.EnableNotifications(func(p []byte) {
			logData(p)
			d, err := ftms.ParseTreadmillData(p)
			if err != nil || h.OnSample == nil {
				return
			}
			h.OnSample(Sample{SpeedKmh: d.SpeedKmh, InclinePct: d.InclinePct, DistanceM: d.DistanceM, EnergyKcal: d.EnergyKcal, HeartRate: d.HeartRate})
		})
		diag.Printf("ble: subscribe treadmill data: %s", errText(err))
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
func (t *bleTreadmill) command(p []byte) (err error) {
	t.cmdMu.Lock()
	defer t.cmdMu.Unlock()
	defer func() { diag.Printf("ble: command % x: %s", p, errText(err)) }()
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

func (t *bleTreadmill) Start() error { return t.command(ftms.StartOrResume()) }

func (t *bleTreadmill) Pause() error { return t.command(ftms.Pause()) }

func (t *bleTreadmill) Stop() error { return t.command(ftms.Stop()) }

func (t *bleTreadmill) SetIncline(pct float64) error {
	return t.command(ftms.SetTargetInclination(pct))
}

// ConnectHeartRate connects to a standard BLE heart rate monitor.
func (b *BLE) ConnectHeartRate(address, name string, reconnect bool, onHR func(int), onClosed func(error)) (io.Closer, error) {
	dev, release, err := b.connect(address, name, reconnect)
	if err != nil {
		return nil, err
	}
	defer release() // keep scanning until the device is fully set up
	chars, err := findChars(dev, ftms.ServiceHeartRate)
	if err == nil {
		c, ok := chars[ftms.CharHeartRateMeasurement]
		if !ok {
			err = errors.New("heart rate measurement not available")
		} else {
			logHR := rawLogger("heart rate")
			err = c.EnableNotifications(func(p []byte) {
				logHR(p)
				if bpm, err := ftms.ParseHeartRate(p); err == nil {
					onHR(bpm)
				}
			})
			diag.Printf("ble: subscribe heart rate: %s", errText(err))
		}
	}
	if err != nil {
		_ = dev.Disconnect()
		return nil, fmt.Errorf("this device is not a heart rate monitor: %w", err)
	}
	return newLink(dev, onClosed), nil
}
