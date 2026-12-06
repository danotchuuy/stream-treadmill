package core

import (
	"testing"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/ftms"
	"github.com/danotchuuy/stream-treadmill/internal/treadmill"
)

type fakeDev struct {
	speed, incline   []float64
	started, stopped int
	paused           int
}

func (f *fakeDev) Info() treadmill.Info {
	return treadmill.Info{Name: "fake", Speed: ftms.Range{Min: 1, Max: 5, Step: 0.1}}
}
func (f *fakeDev) SetSpeed(v float64) error   { f.speed = append(f.speed, v); return nil }
func (f *fakeDev) SetIncline(v float64) error { f.incline = append(f.incline, v); return nil }
func (f *fakeDev) Close() error               { return nil }
func (f *fakeDev) Start() error               { f.started++; return nil }
func (f *fakeDev) Stop() error                { f.stopped++; return nil }
func (f *fakeDev) Pause() error               { f.paused++; return nil }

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

func TestActionStatusHidesWhatCannotRun(t *testing.T) {
	a, _ := newTestApp(t, 5) // at the device maximum of 5 km/h
	err := a.Store.Update(func(c *config.Config) {
		c.Actions = append(c.Actions,
			config.Action{ID: "down", Name: "Slow Down", Enabled: true, Type: config.SpeedDelta, Value: -1},
			config.Action{ID: "inc-down", Name: "Incline Down", Enabled: true, Type: config.InclineDelta, Value: -1},
		)
	})
	if err != nil {
		t.Fatal(err)
	}
	status := func(id string) ActionStatus { return a.Snapshot().Actions[id] }

	if s := status("up"); s.Available || s.Reason != "viewer control is off" {
		t.Fatalf("disarmed: %+v", s)
	}
	a.SetViewerControl(true)
	if s := status("up"); s.Available || s.Reason != "already at the limit" {
		t.Fatalf("speed up at max speed: %+v", s)
	}
	if s := status("down"); !s.Available {
		t.Fatalf("slow down at max speed: %+v", s)
	}
	if s := status("inc-down"); s.Available { // incline is 0, the minimum
		t.Fatalf("incline down at min incline: %+v", s)
	}
	if s := status("cool"); !s.Available { // incline up from 0
		t.Fatalf("incline up at min incline: %+v", s)
	}
	if s := status("off"); s.Available || s.Reason != "disabled" {
		t.Fatalf("disabled action: %+v", s)
	}

	a.mu.Lock()
	a.st.SpeedKmh = 0
	a.mu.Unlock()
	for _, id := range []string{"down", "cool"} { // speed and incline alike
		if s := status(id); s.Available || s.Reason != "the belt is stopped; press Start first" {
			t.Fatalf("stopped belt, %s: %+v", id, s)
		}
	}
	a.mu.Lock()
	a.dev = nil
	a.mu.Unlock()
	if s := status("cool"); s.Available {
		t.Fatalf("no treadmill: %+v", s)
	}
}

func TestStartStopBelt(t *testing.T) {
	a, dev := newTestApp(t, 3)
	if err := a.TestAction("timed"); err != nil { // schedules an undo in 1 s
		t.Fatal(err)
	}
	if err := a.StopBelt(); err != nil || dev.stopped != 1 {
		t.Fatalf("stop: %v, %d", err, dev.stopped)
	}
	time.Sleep(1300 * time.Millisecond)
	if len(dev.incline) != 1 {
		t.Fatalf("an undo ran after the belt was stopped: %v", dev.incline)
	}
	if err := a.PauseBelt(); err != nil || dev.paused != 1 || !a.Snapshot().Paused {
		t.Fatalf("pause: %v, %d", err, dev.paused)
	}
	if err := a.StartBelt(); err != nil || dev.started != 1 || a.Snapshot().Paused {
		t.Fatalf("start: %v, %d", err, dev.started)
	}
	a.dev = nil
	if a.StartBelt() == nil || a.StopBelt() == nil {
		t.Fatal("expected not-connected errors")
	}
}

func TestNudgesStack(t *testing.T) {
	a, dev := newTestApp(t, 3)
	for i := 0; i < 3; i++ { // telemetry stays at 3 throughout
		if err := a.NudgeSpeed(0.5); err != nil {
			t.Fatal(err)
		}
	}
	if got := dev.speed; len(got) != 3 || got[2] != 4.5 {
		t.Fatalf("want 3.5, 4, 4.5; got %v", got)
	}
	if err := a.NudgeIncline(1); err != nil || dev.incline[0] != 1 {
		t.Fatalf("incline: %v %v", err, dev.incline)
	}
}

func TestOnlyStartMovesAHaltedBelt(t *testing.T) {
	a, dev := newTestApp(t, 0)
	if a.NudgeSpeed(0.5) == nil || a.SetSpeed(3) == nil || len(dev.speed) != 0 {
		t.Fatalf("a speed change moved a halted belt: %v", dev.speed)
	}
	if err := a.NudgeIncline(1); err != nil { // incline may be set before starting
		t.Fatal(err)
	}
	// A belt still slowing down after Pause reads as moving, but must not be
	// sped back up until Start is pressed.
	a.st.SpeedKmh = 3
	if err := a.PauseBelt(); err != nil {
		t.Fatal(err)
	}
	if a.NudgeSpeed(0.5) == nil || len(dev.speed) != 0 {
		t.Fatalf("a speed change overrode a pause: %v", dev.speed)
	}
	if s := a.Snapshot().Actions["up"]; s.Available {
		t.Fatal("viewer reward offered while pausing")
	}
	if err := a.StartBelt(); err != nil {
		t.Fatal(err)
	}
	if err := a.NudgeSpeed(0.5); err != nil {
		t.Fatal(err)
	}
}

func TestTotalDistance(t *testing.T) {
	a, _ := newTestApp(t, 3)
	a.st.Treadmill = DeviceState{Status: "connected"}
	gen := a.devGen
	sample := func(m float64) { a.onSample(gen, treadmill.Sample{DistanceM: &m}) }
	sample(100) // first reading only sets the baseline
	sample(350)
	a.ResetSession()
	sample(400)
	if s := a.Snapshot(); s.DistanceM != 50 || s.TotalDistanceM != 300 {
		t.Fatalf("session %v, total %v; want 50 and 300", s.DistanceM, s.TotalDistanceM)
	}
	a.saveTotal()
	if got := a.Store.Get().TotalDistanceM; got != 300 {
		t.Fatalf("saved total %v", got)
	}

	// The simulator must not add to the lifetime total.
	a.st.Treadmill.Simulated = true
	sample(900)
	if s := a.Snapshot(); s.TotalDistanceM != 300 || s.DistanceM != 550 {
		t.Fatalf("simulated walking counted: %+v %v", s.TotalDistanceM, s.DistanceM)
	}
	a.ResetTotal()
	if a.Snapshot().TotalDistanceM != 0 || a.Store.Get().TotalDistanceM != 0 {
		t.Fatal("total not reset")
	}
}
