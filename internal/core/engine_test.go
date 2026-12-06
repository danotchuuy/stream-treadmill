package core

import (
	"testing"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/ftms"
	"github.com/danotchuuy/stream-treadmill/internal/treadmill"
)

type fakeDev struct {
	speed, incline []float64
}

func (f *fakeDev) Info() treadmill.Info {
	return treadmill.Info{Name: "fake", Speed: ftms.Range{Min: 1, Max: 5, Step: 0.1}}
}
func (f *fakeDev) SetSpeed(v float64) error   { f.speed = append(f.speed, v); return nil }
func (f *fakeDev) SetIncline(v float64) error { f.incline = append(f.incline, v); return nil }
func (f *fakeDev) Close() error               { return nil }

func newTestApp(t *testing.T, speed float64) (*App, *fakeDev) {
	t.Helper()
	store, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	err = store.Update(func(c *config.Config) {
		c.Limits = config.Limits{MinSpeedKmh: 2, MaxSpeedKmh: 6, MinInclinePct: 0, MaxInclinePct: 4, CooldownSec: 0}
		c.Actions = []config.Action{
			{ID: "up", Name: "Speed Up", Enabled: true, Type: config.SpeedDelta, Value: 1, CooldownSec: 0},
			{ID: "cool", Name: "Cool", Enabled: true, Type: config.InclineDelta, Value: 1, CooldownSec: 60},
			{ID: "off", Name: "Off", Enabled: false, Type: config.SpeedDelta, Value: 1},
			{ID: "id", Name: "By ID", Enabled: true, Type: config.InclineSet, Value: 3, TwitchRewardID: "r1"},
			{ID: "timed", Name: "Timed", Enabled: true, Type: config.InclineDelta, Value: 2, DurationSec: 1},
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	a := New(store, "")
	dev := &fakeDev{}
	a.dev = dev
	a.st.SpeedKmh = speed
	return a, dev
}

func TestRedeemSafety(t *testing.T) {
	a, dev := newTestApp(t, 3)

	if m, _, _ := a.Redeem("twitch", "x", "Something else", "v"); m {
		t.Fatal("unrelated reward must not match")
	}
	if m, ok, _ := a.Redeem("twitch", "x", " speed up ", "v"); !m || ok {
		t.Fatal("must match by title but be refused while viewer control is off")
	}
	if len(dev.speed) != 0 {
		t.Fatal("treadmill was commanded while disarmed")
	}

	a.SetViewerControl(true)
	if _, ok, _ := a.Redeem("twitch", "x", "Speed Up", "v"); !ok || dev.speed[0] != 4 {
		t.Fatalf("want 4 km/h, got %v", dev.speed)
	}
	// Second redemption stacks on the commanded target, not the lagging
	// telemetry (still 3), and is clamped to the device maximum of 5.
	a.Redeem("twitch", "x", "Speed Up", "v")
	a.Redeem("twitch", "x", "Speed Up", "v")
	if got := dev.speed; len(got) != 2 || got[1] != 5 {
		t.Fatalf("want [4 5] then refusal at the limit, got %v", got)
	}
	if _, ok, _ := a.Redeem("twitch", "x", "Off", "v"); ok {
		t.Fatal("disabled action ran")
	}
	if _, ok, _ := a.Redeem("kick", "x", "Cool", "v"); !ok {
		t.Fatal("first use should run")
	}
	if _, ok, _ := a.Redeem("kick", "x", "Cool", "v"); ok {
		t.Fatal("cooldown ignored")
	}
	// An action bound to a reward ID ignores titles on that platform.
	if m, _, _ := a.Redeem("twitch", "other", "By ID", "v"); m {
		t.Fatal("matched by title despite reward ID")
	}
	if m, ok, _ := a.Redeem("twitch", "r1", "renamed", "v"); !m || !ok || dev.incline[len(dev.incline)-1] != 3 {
		t.Fatalf("reward ID match failed: %v", dev.incline)
	}
}

func TestBeltStoppedAndDisconnected(t *testing.T) {
	a, dev := newTestApp(t, 0)
	a.SetViewerControl(true)
	if _, ok, _ := a.Redeem("twitch", "", "Speed Up", "v"); ok || len(dev.speed) != 0 {
		t.Fatal("viewer started a stopped belt")
	}
	a.dev = nil
	if err := a.TestAction("cool"); err == nil {
		t.Fatal("expected not-connected error")
	}
}

func TestTimedUndo(t *testing.T) {
	a, dev := newTestApp(t, 3)
	if err := a.TestAction("timed"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1300 * time.Millisecond)
	a.engine.cmdMu.Lock()
	got := append([]float64(nil), dev.incline...)
	a.engine.cmdMu.Unlock()
	if len(got) != 2 || got[0] != 2 || got[1] != 0 {
		t.Fatalf("want [2 0], got %v", got)
	}

	// Turning viewer control off cancels pending undos.
	_ = a.TestAction("timed")
	a.SetViewerControl(false)
	time.Sleep(1300 * time.Millisecond)
	if len(dev.incline) != 3 {
		t.Fatalf("undo ran after disarm: %v", dev.incline)
	}
}
