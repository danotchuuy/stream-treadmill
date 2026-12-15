package treadmill

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/diag"
	"github.com/danotchuuy/stream-treadmill/internal/ftms"
	"github.com/danotchuuy/stream-treadmill/internal/urevo"
)

// urevoTreadmill drives a UREVO treadmill through its own protocol instead
// of FTMS, which adds the light strip and the beeper.
type urevoTreadmill struct {
	*link
	info  Info
	write func([]byte) error
	cmdMu sync.Mutex // one command at a time
	acks  chan [2]byte

	mu       sync.Mutex
	last     urevo.Status
	lastAt   time.Time
	states   chan urevo.State // every state change, for Stop to wait on
	wantAt   time.Time        // when the targets below were last commanded
	wantKmh  float64
	wantPct  float64
	switches byte
	swKnown  bool
	onSample func(Sample)
}

// targetsFresh is how long commanded targets are trusted over the status
// reports, which lag while the belt and the incline motor catch up.
const targetsFresh = 10 * time.Second

// ConnectUrevo connects to a UREVO treadmill found by a previous scan and
// switches it to its own protocol.
func (b *BLE) ConnectUrevo(address, name string, reconnect bool, h Handlers) (Device, error) {
	dev, release, err := b.connect(address, name, reconnect)
	if err != nil {
		return nil, err
	}
	defer release() // keep scanning until the device is fully set up
	chars, err := findChars(dev, urevo.Service, urevo.CharNotify, urevo.CharWrite)
	notify, okN := chars[urevo.CharNotify]
	write, okW := chars[urevo.CharWrite]
	if err != nil || !okN || !okW {
		_ = dev.Disconnect()
		return nil, errors.New("this treadmill does not offer the UREVO protocol; turn off " +
			"\"UREVO mode\" on the Devices tab and connect again")
	}

	t := newUrevo(name, func(p []byte) error { _, err := write.Write(p); return err }, h)
	logRaw := rawLogger("urevo")
	err = notify.EnableNotifications(func(p []byte) {
		logRaw(p)
		t.receive(append([]byte(nil), p...))
	})
	diag.Printf("ble: subscribe urevo notifications: %s", errText(err))
	if err == nil {
		err = t.setup()
	}
	if err != nil {
		_ = dev.Disconnect()
		return nil, fmt.Errorf("could not take control of the treadmill: %w", err)
	}
	t.link = newLink(dev, h.OnClosed)
	go t.keepAlive(t.link.stop)
	return t, nil
}

func newUrevo(name string, write func([]byte) error, h Handlers) *urevoTreadmill {
	t := &urevoTreadmill{
		info: Info{Name: name}, write: write,
		acks: make(chan [2]byte, 8), states: make(chan urevo.State, 16),
	}
	t.onSample = h.OnSample
	return t
}

// setup switches the treadmill over and reads what it supports.
func (t *urevoTreadmill) setup() error {
	// The first command silences FTMS and starts the status reports.
	if err := t.command(urevo.StatusRequest(), 0x51); err != nil {
		return err
	}
	// The ranges and switches are nice to have; an older model may not
	// answer, and the safety limits in Settings apply either way.
	for _, q := range []struct {
		frame []byte
		group byte
		what  string
	}{
		{urevo.SpeedRangeRequest(), 0x50, "speed range"},
		{urevo.InclineRangeRequest(), 0x50, "incline range"},
		{urevo.SwitchesRequest(), 0x40, "switches"},
	} {
		if err := t.command(q.frame, q.group); err != nil {
			diag.Printf("urevo: no answer for the %s: %v", q.what, err)
		}
	}
	return nil
}

func (t *urevoTreadmill) receive(p []byte) {
	r, err := urevo.Parse(p)
	if err != nil {
		diag.Printf("urevo: ignoring % x: %v", p, err)
		return
	}
	t.mu.Lock()
	switch {
	case r.Speed != nil:
		t.info.Speed = ftms.Range{Min: r.Speed.Min, Max: r.Speed.Max, Step: 0.1 * urevo.KmPerMile}
	case r.Incline != nil:
		t.info.Incline = ftms.Range{Min: r.Incline.Min, Max: r.Incline.Max, Step: 1}
	case r.Switches != nil:
		t.switches, t.swKnown = *r.Switches, true
	}
	var sample *Sample
	if s := r.Status; s != nil {
		if s.State != t.last.State || t.lastAt.IsZero() {
			diag.Printf("urevo: %s", s.State)
			select {
			case t.states <- s.State:
			default:
			}
		}
		t.last, t.lastAt = *s, time.Now()
		sample = statusSample(*s)
	}
	t.mu.Unlock()

	if sample != nil && t.onSample != nil {
		t.onSample(*sample)
	}
	select {
	case t.acks <- r.Ack:
	default:
	}
}

// statusSample turns a status report into telemetry. Distance is left out:
// the treadmill counts it in hundredths of a mile, so the app's own
// integration of the speed is much smoother.
func statusSample(s urevo.Status) *Sample {
	speed, out := 0.0, Sample{}
	if s.State == urevo.Running || s.State == urevo.Slowing {
		speed = s.SpeedKmh
	}
	out.SpeedKmh = &speed
	countdown := 0
	if s.State == urevo.Countdown {
		countdown = s.Countdown
	}
	out.Countdown = &countdown
	if s.HasSession {
		incline, kcal := s.InclinePct, int(s.EnergyKcal)
		out.InclinePct, out.EnergyKcal = &incline, &kcal
	}
	return &out
}

// command writes one frame and waits for the treadmill to answer with a
// message of the same group; it echoes commands and answers queries.
func (t *urevoTreadmill) command(frame []byte, group byte) (err error) {
	t.cmdMu.Lock()
	defer t.cmdMu.Unlock()
	defer func() { diag.Printf("urevo: command % x: %s", frame, errText(err)) }()
	for len(t.acks) > 0 {
		<-t.acks
	}
	if err := t.write(frame); err != nil {
		return err
	}
	timeout := time.After(3 * time.Second)
	for {
		select {
		case ack := <-t.acks:
			if ack[0] == group {
				return nil
			}
		case <-timeout:
			return errors.New("treadmill did not answer the command")
		}
	}
}

// keepAlive asks for the status again whenever the reports dry up.
func (t *urevoTreadmill) keepAlive(stop <-chan struct{}) {
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
			t.mu.Lock()
			quiet := time.Since(t.lastAt) > 3*time.Second
			t.mu.Unlock()
			if quiet {
				_ = t.command(urevo.StatusRequest(), 0x51)
			}
		}
	}
}

func (t *urevoTreadmill) Info() Info {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.info
}

func (t *urevoTreadmill) state() urevo.State {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.last.State
}

// targets returns the speed and incline to send next: the last ones
// commanded while they are fresh, otherwise what the treadmill reports,
// so a change made on its own console is not undone.
func (t *urevoTreadmill) targets() (kmh, pct float64) {
	if time.Since(t.wantAt) < targetsFresh {
		return t.wantKmh, t.wantPct
	}
	return t.last.SpeedKmh, t.last.InclinePct
}

func (t *urevoTreadmill) setTargets(change func(kmh, pct *float64)) error {
	t.mu.Lock()
	if s := t.last.State; s != urevo.Running {
		t.mu.Unlock()
		return fmt.Errorf("the belt is not running (the treadmill is %s)", s)
	}
	kmh, pct := t.targets()
	change(&kmh, &pct)
	t.mu.Unlock()
	if err := t.command(urevo.SetTargets(kmh, pct), 0x53); err != nil {
		return err
	}
	t.mu.Lock()
	t.wantKmh, t.wantPct, t.wantAt = kmh, pct, time.Now()
	t.mu.Unlock()
	return nil
}

func (t *urevoTreadmill) SetSpeed(kmh float64) error {
	return t.setTargets(func(k, _ *float64) { *k = kmh })
}

func (t *urevoTreadmill) SetIncline(pct float64) error {
	return t.setTargets(func(_, p *float64) { *p = pct })
}

func (t *urevoTreadmill) Start() error {
	switch s := t.state(); s {
	case urevo.Running, urevo.Countdown:
		return nil
	case urevo.Slowing:
		return errors.New("the belt is still slowing down; try again in a moment")
	case urevo.Paused:
		return t.command(urevo.Resume(), 0x53)
	}
	return t.command(urevo.Start(), 0x53)
}

func (t *urevoTreadmill) Pause() error {
	switch t.state() {
	case urevo.Running, urevo.Countdown:
		return t.command(urevo.Pause(), 0x53)
	}
	return nil // already halted
}

// Stop ends the session. Like the phone app it pauses first and sends the
// stop once the belt has halted.
func (t *urevoTreadmill) Stop() error {
	switch t.state() {
	case urevo.Idle, urevo.Ended:
		return nil
	case urevo.Running, urevo.Countdown:
		for len(t.states) > 0 {
			<-t.states
		}
		if err := t.command(urevo.Pause(), 0x53); err != nil {
			return err
		}
		fallthrough
	case urevo.Slowing:
		deadline := time.After(15 * time.Second)
		for t.state() != urevo.Paused {
			select {
			case <-t.states:
			case <-deadline:
				return errors.New("the belt was paused, but the treadmill did not confirm it had halted, " +
					"so the session was not ended")
			}
		}
	}
	return t.command(urevo.Stop(), 0x53)
}

func (t *urevoTreadmill) SetLight(effect, r, g, b byte) error {
	return t.command(urevo.SetLight(effect, r, g, b), 0x40)
}

func (t *urevoTreadmill) Switches() (strip, beep, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.switches&urevo.SwitchLight != 0, t.switches&urevo.SwitchBeep != 0, t.swKnown
}

// setSwitch flips a switch if it is not already as wanted. The treadmill
// only has a toggle, so the current state is asked for first.
func (t *urevoTreadmill) setSwitch(which byte, on bool) error {
	if err := t.command(urevo.SwitchesRequest(), 0x40); err != nil {
		return err
	}
	t.mu.Lock()
	isOn := t.switches&which != 0
	t.mu.Unlock()
	if isOn == on {
		return nil
	}
	return t.command(urevo.ToggleSwitch(which), 0x40)
}

func (t *urevoTreadmill) SetLightStrip(on bool) error { return t.setSwitch(urevo.SwitchLight, on) }
func (t *urevoTreadmill) SetBeep(on bool) error       { return t.setSwitch(urevo.SwitchBeep, on) }
