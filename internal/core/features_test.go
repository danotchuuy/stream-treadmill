package core

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/treadmill"
	"github.com/danotchuuy/stream-treadmill/internal/twitch"
)

// walk feeds one telemetry sample as if dt seconds had passed since the last.
func walk(a *App, dt float64, s treadmill.Sample) {
	a.mu.Lock()
	if !a.lastSample.IsZero() {
		a.lastSample = time.Now().Add(-time.Duration(dt * float64(time.Second)))
	}
	gen := a.devGen
	a.mu.Unlock()
	a.onSample(gen, s)
}

func TestCalorieEstimateAndZones(t *testing.T) {
	// 5 km/h on the flat at 75 kg: about 266 kcal an hour.
	if got := kcalPerSecond(5, 0, 75) * 3600; math.Abs(got-266) > 2 {
		t.Fatalf("walking estimate %v kcal/h", got)
	}
	if up, flat := kcalPerSecond(5, 10, 75), kcalPerSecond(5, 0, 75); up <= flat*1.5 {
		t.Fatalf("a 10%% grade should cost much more: %v vs %v", up, flat)
	}
	if kcalPerSecond(0, 0, 75) != 0 || kcalPerSecond(5, -3, 75) != kcalPerSecond(5, 0, 75) {
		t.Fatal("standing still burns nothing here; downhill counts as level")
	}
	for bpm, want := range map[int]int{0: 0, 100: 1, 115: 2, 130: 3, 150: 4, 175: 5} {
		if got := heartRateZone(bpm, 180); got != want {
			t.Fatalf("zone for %d bpm: got %d, want %d", bpm, got, want)
		}
	}
}

func TestCaloriesElevationAndSplitPackets(t *testing.T) {
	a, _ := newTestApp(t, 0)
	a.st.Treadmill = DeviceState{Status: "connected"}
	speed, incline := 5.0, 10.0
	dist := func(m float64) *float64 { return &m }
	kcal := func(v int) *int { return &v }

	// No energy from the machine yet: estimated from weight.
	walk(a, 0, treadmill.Sample{SpeedKmh: &speed, InclinePct: &incline, DistanceM: dist(0)})
	walk(a, 60, treadmill.Sample{DistanceM: dist(100)})
	s := a.Snapshot()
	if s.DistanceM != 100 || s.ElevationM != 10 {
		t.Fatalf("distance %v climb %v; want 100 and 10", s.DistanceM, s.ElevationM)
	}
	// A 60 s gap is not counted as walking, so the estimate adds nothing.
	if s.CaloriesKcal != 0 {
		t.Fatalf("calories over a telemetry gap: %v", s.CaloriesKcal)
	}
	walk(a, 2, treadmill.Sample{DistanceM: dist(103)})
	want := kcalPerSecond(5, 10, 75) * 2
	if got := a.Snapshot().CaloriesKcal; math.Abs(got-want) > want*0.05 {
		t.Fatalf("estimated %v kcal, want about %v", got, want)
	}

	// Once the machine reports energy, its count is used, and packets that
	// carry only speed (FTMS may split its data) add neither kcal nor metres.
	before := a.Snapshot()
	walk(a, 1, treadmill.Sample{DistanceM: dist(104), EnergyKcal: kcal(40)}) // baseline
	walk(a, 1, treadmill.Sample{SpeedKmh: &speed})
	walk(a, 1, treadmill.Sample{DistanceM: dist(106), EnergyKcal: kcal(43)})
	s = a.Snapshot()
	if got := s.CaloriesKcal - before.CaloriesKcal; got != 3 {
		t.Fatalf("machine calories added %v, want 3", got)
	}
	if s.DistanceM != 106 {
		t.Fatalf("distance %v, want 106", s.DistanceM)
	}

	a.ResetSession()
	if s := a.Snapshot(); s.CaloriesKcal != 0 || s.ElevationM != 0 || s.DistanceM != 0 {
		t.Fatalf("session not reset: %+v", s)
	}
}

func TestHeartRateGuard(t *testing.T) {
	defer func(a, b time.Duration) { guardTrip, guardClear = a, b }(guardTrip, guardClear)
	guardTrip, guardClear = 0, 0

	a, dev := newTestApp(t, 3)
	_ = a.Store.Update(func(c *config.Config) {
		c.Limits.HeartRateLimit = 150
		c.Actions = append(c.Actions,
			config.Action{ID: "down", Name: "Slow Down", Enabled: true, Type: config.SpeedDelta, Value: -0.5},
			config.Action{ID: "long", Name: "Long", Enabled: true, Type: config.InclineDelta, Value: 2, DurationSec: 600})
	})
	a.SetViewerControl(true)
	if _, ok, _ := a.Redeem("twitch", "", "Long", "v"); !ok {
		t.Fatal("timed action should run before the guard trips")
	}

	hr := func(bpm int) { a.mu.Lock(); a.setHeartRateLocked(bpm, 150); a.mu.Unlock() }
	hr(149)
	hr(155) // starts the clock
	if a.Snapshot().HRGuard {
		t.Fatal("guard must not trip on a single reading")
	}
	hr(156)
	s := a.Snapshot()
	if !s.HRGuard || s.Actions["up"].Available || !strings.Contains(s.Actions["up"].Reason, "heart rate") {
		t.Fatalf("guard should hide harder actions: guard=%v up=%+v", s.HRGuard, s.Actions["up"])
	}
	if !s.Actions["down"].Available {
		t.Fatalf("easier actions stay available: %+v", s.Actions["down"])
	}
	if _, ok, _ := a.Redeem("twitch", "", "Speed Up", "v"); ok {
		t.Fatal("viewer made it harder while the guard was tripped")
	}
	if _, ok, _ := a.Redeem("twitch", "", "Slow Down", "v"); !ok {
		t.Fatal("slowing down should still work")
	}
	// The operator's own test button is not guarded.
	if err := a.TestAction("up"); err != nil {
		t.Fatal(err)
	}
	// The harder timed effect is undone early.
	deadline := time.Now().Add(2 * time.Second)
	for {
		a.engine.cmdMu.Lock()
		n := len(dev.incline)
		a.engine.cmdMu.Unlock()
		if n == 2 && dev.incline[1] == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("incline commands %v; want the +2 undone", dev.incline)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if al := a.Snapshot().Alerts; len(al) == 0 || al[0].EndsMs > time.Now().UnixMilli() {
		t.Fatalf("the countdown should have ended: %+v", al)
	}

	hr(150) // not yet under the margin
	hr(150)
	if !a.Snapshot().HRGuard {
		t.Fatal("guard cleared without dropping below the margin")
	}
	hr(140)
	hr(139)
	if a.Snapshot().HRGuard {
		t.Fatal("guard should clear once the heart rate is back down")
	}
	// Losing the monitor clears it too rather than leaving it stuck.
	hr(160)
	hr(160)
	hr(0)
	if a.Snapshot().HRGuard {
		t.Fatal("guard stuck on after the heart rate went away")
	}
}

func TestAlerts(t *testing.T) {
	a, _ := newTestApp(t, 3)
	a.SetViewerControl(true)
	if _, ok, _ := a.Redeem("twitch", "", "Speed Up", "Sam"); !ok {
		t.Fatal("redeem failed")
	}
	_ = a.TestAction("timed")
	al := a.Snapshot().Alerts
	if len(al) != 2 || al[0].User != "Sam" || al[0].Applied != 1 || al[0].Incline || al[0].EndsMs != 0 {
		t.Fatalf("unexpected alerts: %+v", al)
	}
	if !al[1].Incline || al[1].Applied != 2 || al[1].EndsMs <= time.Now().UnixMilli() {
		t.Fatalf("timed alert should carry its end time: %+v", al[1])
	}
	// A refused redemption announces nothing.
	a.SetViewerControl(false)
	a.Redeem("twitch", "", "Speed Up", "Sam")
	al = a.Snapshot().Alerts
	if len(al) != 2 {
		t.Fatalf("refused redemption was announced: %+v", al)
	}
	// Disarming cancelled the undo, so the countdown is over.
	if al[1].EndsMs > time.Now().UnixMilli() {
		t.Fatal("countdown still running after its undo was cancelled")
	}
}

func TestTriggers(t *testing.T) {
	acts := []config.Action{
		{ID: "a", Enabled: true, BitsMin: 100, OnSub: true},
		{ID: "b", Enabled: true, BitsMin: 500, GiftMin: 5},
		{ID: "c", Enabled: false, BitsMin: 1000, OnSub: true, GiftMin: 1},
		{ID: "d", Enabled: true, OnSub: true},
	}
	for _, tc := range []struct {
		kind   string
		amount int
		want   string
	}{
		{twitch.Cheer, 50, ""}, {twitch.Cheer, 100, "a"}, {twitch.Cheer, 499, "a"},
		{twitch.Cheer, 500, "b"}, {twitch.Cheer, 5000, "b"}, // "c" is disabled
		{twitch.Sub, 0, "a"}, {twitch.Gift, 1, ""}, {twitch.Gift, 10, "b"},
	} {
		got, found := pickTrigger(acts, tc.kind, tc.amount)
		if got.ID != tc.want || found != (tc.want != "") {
			t.Errorf("%s %d: got %q, want %q", tc.kind, tc.amount, got.ID, tc.want)
		}
	}

	a, dev := newTestApp(t, 3)
	_ = a.Store.Update(func(c *config.Config) { c.Actions[0].BitsMin = 100 })
	if a.Trigger(twitch.Cheer, "Sam", 250) && len(dev.speed) != 0 {
		t.Fatal("a cheer moved the treadmill with viewer control off")
	}
	a.SetViewerControl(true)
	if !a.Trigger(twitch.Cheer, "Sam", 250) || len(dev.speed) != 1 || dev.speed[0] != 4 {
		t.Fatalf("cheer should run the action: %v", dev.speed)
	}
	if a.Trigger(twitch.Cheer, "Sam", 10) || a.Trigger(twitch.Sub, "Sam", 0) {
		t.Fatal("nothing is mapped to these")
	}
	if e := a.Snapshot().Log[0]; e.Platform != "twitch · 250 bits" || e.User != "Sam" || !e.OK {
		t.Fatalf("log entry: %+v", e)
	}
}

func TestChatCommands(t *testing.T) {
	a, _ := newTestApp(t, 4.828032) // 3 mph
	a.st.Treadmill = DeviceState{Status: "connected"}
	a.st.DistanceM, a.st.CaloriesKcal, a.st.HeartRate = 1609.344, 123.4, 120
	if a.ChatReply("!speed") != "" {
		t.Fatal("commands are off by default")
	}
	_ = a.Store.Update(func(c *config.Config) { c.Chat.Enabled = true })
	if got := a.ChatReply("  !SPEED please"); got != "Speed: 3.0 mph at 0.0% incline." {
		t.Fatalf("got %q", got)
	}
	if a.ChatReply("!speed") != "" {
		t.Fatal("the same command must not be answered twice in a row")
	}
	if got := a.ChatReply("!miles"); !strings.HasPrefix(got, "Distance this stream: 1.00 mi.") {
		t.Fatalf("got %q", got)
	}
	if got := a.ChatReply("!pace"); got != "Pace: 20:00 per mi." {
		t.Fatalf("got %q", got)
	}
	if got := a.ChatReply("!hr"); got != "Heart rate: 120 bpm." {
		t.Fatalf("got %q", got)
	}
	for _, text := range []string{"hello", "!unknown", "speed", ""} {
		if got := a.ChatReply(text); got != "" {
			t.Fatalf("%q answered with %q", text, got)
		}
	}
	_ = a.Store.Update(func(c *config.Config) { c.Units = "metric" })
	if got := a.ChatReply("!treadmill"); !strings.Contains(got, "4.8 km/h") || !strings.Contains(got, "1.61 km") || !strings.Contains(got, "123 kcal") {
		t.Fatalf("got %q", got)
	}
}

func TestSessionHistory(t *testing.T) {
	a, _ := newTestApp(t, 0)
	a.st.Treadmill = DeviceState{Status: "connected"}
	speed := 5.0
	dist := func(m float64) *float64 { return &m }
	hr := func(v int) *int { return &v }

	walk(a, 0, treadmill.Sample{SpeedKmh: &speed, DistanceM: dist(0), HeartRate: hr(100)})
	walk(a, 2, treadmill.Sample{DistanceM: dist(30), HeartRate: hr(100)})
	a.saveSession()
	if n := len(a.History.List()); n != 0 {
		t.Fatalf("a few steps should not be recorded, got %d sessions", n)
	}
	walk(a, 2, treadmill.Sample{DistanceM: dist(200), HeartRate: hr(140)})
	a.saveSession()
	a.saveSession() // unchanged: no second entry
	list := a.History.List()
	if len(list) != 1 || list[0].DistanceM != 200 || list[0].MovingSec < 3.9 || list[0].MaxHeartRate != 140 || list[0].AvgHeartRate != 120 {
		t.Fatalf("unexpected history: %+v", list)
	}

	// The session keeps growing under the same entry until it is reset.
	walk(a, 2, treadmill.Sample{DistanceM: dist(300)})
	a.ResetSession()
	if list = a.History.List(); len(list) != 1 || list[0].DistanceM != 300 {
		t.Fatalf("reset should file the session: %+v", list)
	}
	time.Sleep(2 * time.Millisecond) // a new session gets a new start time
	walk(a, 2, treadmill.Sample{DistanceM: dist(400)})
	a.Close()
	if list = a.History.List(); len(list) != 2 || list[0].DistanceM != 100 {
		t.Fatalf("want a second session of 100 m, newest first: %+v", list)
	}
}
