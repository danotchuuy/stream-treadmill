package core

import (
	"testing"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/treadmill"
	"github.com/danotchuuy/stream-treadmill/internal/twitch"
)

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestRetryAfterDrop(t *testing.T) {
	defer func(d []time.Duration) { retryDelays = d }(retryDelays)
	retryDelays = []time.Duration{20 * time.Millisecond}

	a, _ := newTestApp(t, 3)
	defer a.Close()
	drop := func() {
		a.mu.Lock()
		a.dropTreadmillLocked("link lost")
		a.scheduleRetryLocked("treadmill", 1)
		a.mu.Unlock()
	}

	// Nothing remembered: nothing to reconnect to.
	drop()
	if s := a.Snapshot().Treadmill; s.Retry != 0 || s.Error != "link lost" {
		t.Fatalf("retry without a remembered device: %+v", s)
	}

	// An empty address stands for the simulator, which always connects.
	_ = a.Store.Update(func(c *config.Config) { c.Devices.Treadmill = config.SavedDevice{Name: "Sim"} })
	drop()
	if s := a.Snapshot().Treadmill; s.Retry != 1 {
		t.Fatalf("want a retry scheduled: %+v", s)
	}
	waitFor(t, "the reconnect", func() bool { return a.Snapshot().Treadmill.Status == "connected" })
	if s := a.Snapshot().Treadmill; s.Retry != 0 {
		t.Fatalf("retry should be over once connected: %+v", s)
	}

	// Disconnecting by hand, or turning the option off, stops the retrying.
	drop()
	a.DisconnectTreadmill()
	time.Sleep(60 * time.Millisecond)
	if s := a.Snapshot().Treadmill; s.Status != "disconnected" || s.Retry != 0 {
		t.Fatalf("manual disconnect did not stop the retry: %+v", s)
	}
	_ = a.SetRetryOnDrop(false)
	drop()
	if s := a.Snapshot(); s.Treadmill.Retry != 0 || s.RetryOnDrop {
		t.Fatalf("retry scheduled with the option off: %+v", s.Treadmill)
	}
}

func TestProgram(t *testing.T) {
	a, dev := newTestApp(t, 3)
	_ = a.Store.Update(func(c *config.Config) {
		c.Programs = []config.Program{{
			ID: "p", Name: "Intervals", Rounds: 2, SetIncline: true, LockViewers: true,
			Steps: []config.ProgramStep{{DurationSec: 10, SpeedKmh: 4, InclinePct: 1}, {DurationSec: 20, SpeedKmh: 9, InclinePct: 0}},
		}}
	})
	if a.StartProgram("nope") == nil {
		t.Fatal("unknown program started")
	}
	if err := a.StartProgram("p"); err != nil {
		t.Fatal(err)
	}
	// tick advances the program's clock by sec seconds of walking.
	tick := func(sec float64) {
		a.mu.Lock()
		if a.program != nil {
			a.program.elapsed += sec
			a.program.last = time.Now()
		}
		a.mu.Unlock()
		a.programTick()
	}
	tick(0)
	if len(dev.speed) != 1 || dev.speed[0] != 4 || len(dev.incline) != 1 || dev.incline[0] != 1 {
		t.Fatalf("step 1 targets: speed %v incline %v", dev.speed, dev.incline)
	}
	s := a.Snapshot()
	if p := s.Program; p == nil || p.Step != 1 || p.Steps != 2 || p.Round != 1 || !p.HasNext || p.NextSpeedKmh != 9 || p.Waiting {
		t.Fatalf("status: %+v", s.Program)
	}
	a.SetViewerControl(true)
	if st := a.Snapshot().Actions["up"]; st.Available {
		t.Fatal("viewer actions should be locked out by this program")
	}

	tick(10) // step 1 over; step 2 asks for 9 km/h, clamped to the 5 km/h the machine allows
	if n := len(dev.speed); n != 2 || dev.speed[1] != 5 {
		t.Fatalf("step 2 speed: %v", dev.speed)
	}

	// Pausing the belt freezes the clock; resuming re-sends the step.
	_ = a.PauseBelt()
	tick(100)
	if p := a.Snapshot().Program; p == nil || p.Step != 2 || !p.Waiting {
		t.Fatalf("program should wait while paused: %+v", p)
	}
	a.mu.Lock()
	a.halted, a.st.Paused, a.program.elapsed = false, false, 0
	a.engine.speed = nil
	a.st.SpeedKmh = 2
	a.mu.Unlock()
	tick(0)
	if n := len(dev.speed); n != 3 || dev.speed[2] != 5 {
		t.Fatalf("step 2 should be re-sent after resuming: %v", dev.speed)
	}

	if err := a.SkipProgramStep(); err != nil {
		t.Fatal(err)
	}
	if p := a.Snapshot().Program; p == nil || p.Step != 1 || p.Round != 2 || p.HasNext == false {
		t.Fatalf("after skipping into round 2: %+v", p)
	}
	tick(0)
	tick(10)
	if p := a.Snapshot().Program; p == nil || p.Step != 2 || p.HasNext {
		t.Fatalf("last step of the last round has no next: %+v", p)
	}
	tick(20)
	if a.Snapshot().Program != nil {
		t.Fatal("program should finish after its last round")
	}
	if a.SkipProgramStep() == nil {
		t.Fatal("skip with no program")
	}

	// Stop ends a program; it never restarts the belt.
	_ = a.StartProgram("p")
	_ = a.StopBelt()
	if a.Snapshot().Program != nil {
		t.Fatal("stopping the belt should end the program")
	}
}

func TestProgramKeepsTimedViewerEffects(t *testing.T) {
	a, dev := newTestApp(t, 3)
	_ = a.Store.Update(func(c *config.Config) {
		c.Limits.MaxInclinePct = 10
		c.Programs = []config.Program{{
			ID: "p", Name: "Hills", SetIncline: true,
			Steps: []config.ProgramStep{{DurationSec: 10, SpeedKmh: 3, InclinePct: 1}, {DurationSec: 10, SpeedKmh: 3, InclinePct: 4}},
		}}
	})
	_ = a.StartProgram("p")
	a.programTick() // incline 1
	a.SetViewerControl(true)
	if _, ok, _ := a.Redeem("twitch", "", "Timed", "v"); !ok { // +2 for a second
		t.Fatal("redeem failed")
	}
	a.mu.Lock()
	a.program.elapsed = 10
	a.mu.Unlock()
	a.programTick() // step 2: 4, plus the viewer's 2
	waitFor(t, "the timed undo", func() bool {
		a.engine.cmdMu.Lock()
		defer a.engine.cmdMu.Unlock()
		return len(dev.incline) == 4
	})
	want := []float64{1, 3, 6, 4}
	for i, v := range want {
		if dev.incline[i] != v {
			t.Fatalf("incline commands %v, want %v", dev.incline, want)
		}
	}
}

func TestLeaderboardRaidAndHype(t *testing.T) {
	a, dev := newTestApp(t, 3)
	_ = a.Store.Update(func(c *config.Config) {
		c.Chat.Enabled = true
		c.Limits.MaxInclinePct = 40
		c.Actions = []config.Action{
			{ID: "r", Name: "Raid", Enabled: true, Type: config.InclineDelta, Value: 1, RaidMin: 10},
			{ID: "h2", Name: "Hype 2", Enabled: true, Type: config.InclineDelta, Value: 2, HypeLevel: 2},
		}
	})
	a.SetViewerControl(true)
	a.onTwitchEvent(twitch.Event{Kind: twitch.Raid, User: "Ana", Amount: 5})
	a.onTwitchEvent(twitch.Event{Kind: twitch.Raid, User: "Ana", Amount: 50})
	a.onTwitchEvent(twitch.Event{Kind: twitch.Raid, User: "Ana", Amount: 12})
	a.onTwitchEvent(twitch.Event{Kind: twitch.Raid, User: "Bo", Amount: 12})
	if len(dev.incline) != 3 {
		t.Fatalf("three raids were big enough: %v", dev.incline)
	}
	// Level 1 has no action; level 2 fires once however often it is reported.
	for _, ev := range []twitch.Event{
		{Kind: twitch.Hype, Amount: 1, Text: "begin"}, {Kind: twitch.Hype, Amount: 2}, {Kind: twitch.Hype, Amount: 2},
		{Kind: twitch.Hype, Amount: 3}, {Kind: twitch.Hype, Amount: 2},
	} {
		a.onTwitchEvent(ev)
	}
	if len(dev.incline) != 4 {
		t.Fatalf("hype level 2 should fire exactly once: %v", dev.incline)
	}
	a.onTwitchEvent(twitch.Event{Kind: twitch.Hype, Amount: 2, Text: "begin"}) // a new train
	if len(dev.incline) != 5 {
		t.Fatalf("a new train starts over: %v", dev.incline)
	}

	l := a.Snapshot().Leaders
	if len(l) != 2 || l[0] != (Leader{"Ana", 2}) || l[1] != (Leader{"Bo", 1}) {
		t.Fatalf("leaders: %+v", l)
	}
	if got := a.ChatReply("!top"); got != "Most treadmill actions this stream: Ana (2), Bo (1)." {
		t.Fatalf("got %q", got)
	}
	a.ResetSession()
	if len(a.Snapshot().Leaders) != 0 {
		t.Fatal("leaderboard should reset with the session")
	}
}

func TestSessionSeries(t *testing.T) {
	a, _ := newTestApp(t, 0)
	a.st.Treadmill = DeviceState{Status: "connected"}
	speed := 5.0
	dist := func(m float64) *float64 { return &m }
	walk(a, 0, treadmill.Sample{SpeedKmh: &speed, DistanceM: dist(0)})
	walk(a, 2, treadmill.Sample{DistanceM: dist(60)})
	walk(a, 2, treadmill.Sample{DistanceM: dist(70)}) // too soon for another reading
	a.mu.Lock()
	a.sess.lastPoint = time.Now().Add(-time.Minute)
	a.mu.Unlock()
	walk(a, 2, treadmill.Sample{DistanceM: dist(90)})
	a.saveSession()
	list := a.History.List()
	if len(list) != 1 {
		t.Fatalf("history: %+v", list)
	}
	pts := a.History.Series(list[0].ID)
	if len(pts) != 2 || pts[0].DistanceM != 60 || pts[1].DistanceM != 90 || pts[1].SpeedKmh != 5 {
		t.Fatalf("readings: %+v", pts)
	}
	_ = a.History.Delete(list[0].ID)
	if len(a.History.Series(list[0].ID)) != 0 {
		t.Fatal("readings should go with the session")
	}
}

func TestRunCommand(t *testing.T) {
	a, dev := newTestApp(t, 3)
	for _, cmd := range []string{"speedUp", "inclineUp", "pause", "viewerControl"} {
		if err := a.RunCommand(cmd); err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
	}
	if len(dev.speed) != 1 || dev.speed[0] != 3.16 || dev.incline[0] != 0.5 || dev.paused != 1 || !a.Snapshot().ViewerControl {
		t.Fatalf("speed %v incline %v paused %d", dev.speed, dev.incline, dev.paused)
	}
	if a.RunCommand("explode") == nil {
		t.Fatal("unknown command accepted")
	}
}
