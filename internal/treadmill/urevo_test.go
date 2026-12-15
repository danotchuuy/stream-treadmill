package treadmill

import (
	"encoding/hex"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/urevo"
)

// fakeUrevo answers the way the captured URTM064 did.
type fakeUrevo struct {
	mu       sync.Mutex
	t        *urevoTreadmill
	sent     []string
	state    urevo.State
	speed    byte
	incline  byte
	switches byte
}

func (f *fakeUrevo) reply(payload ...byte) { go f.t.receive(urevo.Frame(payload...)) }

func (f *fakeUrevo) status() {
	if f.state == urevo.Idle {
		f.reply(0x51, 0, 0)
		return
	}
	f.reply(0x51, byte(f.state), f.speed, f.incline, 12, 0, 1, 0, 30, 0, 0, 0, 0, 0, 0, 0, 9, 0, 0x36, 6, 0x11, 0x31)
}

func (f *fakeUrevo) write(p []byte) error {
	b, err := urevo.Unframe(p)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, hex.EncodeToString(b))
	switch {
	case b[0] == 0x51:
		f.status()
	case b[0] == 0x50 && b[1] == 2:
		f.reply(0x50, 2, 40, 6, 0xda)
	case b[0] == 0x50 && b[1] == 3:
		f.reply(0x50, 3, 140, 0, 0x5f)
	case b[0] == 0x40 && b[1] == 2:
		f.reply(0x40, 2, f.switches)
	case b[0] == 0x40 && b[1] == 3:
		f.switches ^= b[2]
		f.reply(0x40, 3, f.switches)
	case b[0] == 0x40 && b[1] == 0:
		f.reply(0x40, 0, 1)
	case b[0] == 0x53:
		f.reply(b...)
		switch b[1] {
		case 1, 9:
			f.state, f.speed = urevo.Running, 6
		case 2:
			f.speed, f.incline = b[2], b[3]
		case 0x0a:
			f.state = urevo.Slowing
			go func() {
				time.Sleep(30 * time.Millisecond)
				f.mu.Lock()
				f.state, f.speed = urevo.Paused, 0
				f.status()
				f.mu.Unlock()
			}()
		case 3:
			f.state = urevo.Idle
		}
		f.status()
	}
	return nil
}

func TestUrevoDriver(t *testing.T) {
	var mu sync.Mutex
	var last Sample
	f := &fakeUrevo{switches: 0x0d}
	dev := newUrevo("URTM064", f.write, Handlers{OnSample: func(s Sample) { mu.Lock(); last = s; mu.Unlock() }})
	f.t = dev
	if err := dev.setup(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.sent, " "); got != "51 5002 5003 4002" {
		t.Fatalf("setup sent %q", got)
	}
	info := dev.Info()
	if info.Speed.Max < 6.4 || info.Speed.Max > 6.5 || info.Incline.Max != 14 {
		t.Fatalf("ranges: %+v", info)
	}
	if strip, beep, ok := dev.Switches(); !strip || !beep || !ok {
		t.Fatal("switches not read")
	}

	// Nothing moves a belt that is not running.
	if err := dev.SetSpeed(3); err == nil {
		t.Fatal("speed was set on an idle treadmill")
	}
	wait := func(what string, ok func() bool) {
		t.Helper()
		for i := 0; i < 200; i++ {
			if ok() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", what)
	}
	if err := dev.Start(); err != nil {
		t.Fatal(err)
	}
	wait("running", func() bool { return dev.state() == urevo.Running })

	// Speed and incline travel together; each keeps the other's target.
	if err := dev.SetSpeed(2 * urevo.KmPerMile); err != nil {
		t.Fatal(err)
	}
	if err := dev.SetIncline(3); err != nil {
		t.Fatal(err)
	}
	if err := dev.SetSpeed(2.5 * urevo.KmPerMile); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	got := strings.Join(f.sent[5:], " ")
	f.mu.Unlock()
	if got != "53021400 5302141e 5302191e" {
		t.Fatalf("targets sent %q", got)
	}
	wait("telemetry", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return last.SpeedKmh != nil && *last.SpeedKmh > 4 && last.InclinePct != nil && *last.InclinePct == 3 && last.DistanceM == nil
	})

	// Stop pauses, waits for the belt to halt, then ends the session.
	if err := dev.Stop(); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	got = strings.Join(f.sent[8:], " ")
	f.mu.Unlock()
	if got != "530a 5303" {
		t.Fatalf("stop sent %q", got)
	}
	wait("idle", func() bool { return dev.state() == urevo.Idle })
	mu.Lock()
	if *last.SpeedKmh != 0 {
		t.Fatalf("speed after stop: %v", *last.SpeedKmh)
	}
	mu.Unlock()

	// Lights: a colour, then the strip off; turning it off twice toggles once.
	if err := dev.SetLight(urevo.LightColor, 0xff, 0, 0); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := dev.SetLightStrip(false); err != nil {
			t.Fatal(err)
		}
	}
	if err := dev.SetBeep(true); err != nil { // already on
		t.Fatal(err)
	}
	f.mu.Lock()
	got = strings.Join(f.sent[10:], " ")
	f.mu.Unlock()
	want := "4000ff000001 4002 400304" + strings.Repeat("00", 14) + " 4002 4002"
	if got != want {
		t.Fatalf("lights sent %q, want %q", got, want)
	}
	if strip, beep, _ := dev.Switches(); strip || !beep {
		t.Fatalf("switches: strip=%v beep=%v", strip, beep)
	}
}
