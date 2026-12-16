package core

import (
	"testing"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/treadmill"
)

func TestOverlayHidden(t *testing.T) {
	a, _ := newTestApp(t, 3)
	if a.Snapshot().OverlayHidden {
		t.Fatal("the overlay starts hidden")
	}
	if err := a.RunCommand("overlay"); err != nil {
		t.Fatal(err)
	}
	if !a.Snapshot().OverlayHidden || !a.Store.Get().OverlayHidden {
		t.Fatal("the command did not hide the overlay")
	}
	if err := a.SetOverlayHidden(false); err != nil {
		t.Fatal(err)
	}
	if a.Snapshot().OverlayHidden {
		t.Fatal("the overlay stayed hidden")
	}
}

func TestTestMode(t *testing.T) {
	a, _ := newTestApp(t, 3)
	speed := 5.0
	walk := func(toM float64) {
		a.mu.Lock()
		a.lastSample = time.Now().Add(-time.Second)
		a.mu.Unlock()
		a.onSample(a.devGen, treadmill.Sample{SpeedKmh: &speed, DistanceM: &toM})
	}
	walk(0)
	walk(600) // a real session
	if err := a.SetTestMode(true); err != nil {
		t.Fatal(err)
	}
	s := a.Snapshot()
	if !s.TestMode || s.DistanceM != 0 || s.TotalDistanceM != 600 {
		t.Fatalf("after turning test mode on: %+v", s)
	}
	time.Sleep(5 * time.Millisecond) // sessions are told apart by their start time
	walk(700)
	walk(2700) // 2.1 km that must not count
	if err := a.SetTestMode(false); err != nil {
		t.Fatal(err)
	}
	s = a.Snapshot()
	if s.TestMode || s.TotalDistanceM != 600 {
		t.Fatalf("test walking reached the lifetime total: %v", s.TotalDistanceM)
	}
	if n := len(s.Alerts); n != 0 {
		t.Fatalf("test walking set a record: %+v", s.Alerts)
	}

	list := a.History.List()
	if len(list) != 2 {
		t.Fatalf("sessions: %+v", list)
	}
	// Newest first.
	if !list[0].Test || list[0].DistanceM != 2100 || list[1].Test || list[1].DistanceM != 600 {
		t.Fatalf("sessions: %+v", list)
	}
	r := a.History.Records(time.Now())
	if r.Sessions != 1 || r.LongestM.Value != 600 {
		t.Fatalf("records count the test session: %+v", r)
	}
}
