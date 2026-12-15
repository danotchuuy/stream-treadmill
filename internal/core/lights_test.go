package core

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/config"
)

// litDev is the fake treadmill with a light strip.
type litDev struct {
	*fakeDev
	mu     sync.Mutex
	lights []string
	strip  bool
}

func (d *litDev) SetLight(effect, r, g, b byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lights = append(d.lights, string([]byte{'0' + effect})+":"+strings.ToLower(hex3(r, g, b)))
	return nil
}
func (d *litDev) SetLightStrip(on bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.strip = on
	d.lights = append(d.lights, map[bool]string{true: "strip on", false: "strip off"}[on])
	return nil
}
func (d *litDev) SetBeep(bool) error { return nil }
func (d *litDev) Switches() (bool, bool, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.strip, true, true
}
func (d *litDev) sent() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return strings.Join(d.lights, ", ")
}

func hex3(r, g, b byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, 6)
	for _, v := range []byte{r, g, b} {
		out = append(out, digits[v>>4], digits[v&15])
	}
	return string(out)
}

func TestLightActions(t *testing.T) {
	a, fake := newTestApp(t, 3)
	red := config.Action{ID: "red", Name: "Lights: red", Enabled: true, Type: config.LightSet,
		Light: config.Light{Effect: 1, Color: "#ff0000"}, DurationSec: 1}
	rainbow := config.Action{ID: "rainbow", Name: "Lights: rainbow", Enabled: true, Type: config.LightSet,
		Light: config.Light{Effect: 3}}
	_ = a.Store.Update(func(c *config.Config) {
		c.Actions = append(c.Actions, red, rainbow)
		c.Limits.CooldownSec = 0
	})

	// A treadmill without controllable lights hides and refuses the action.
	a.SetViewerControl(true)
	if st := a.Snapshot().Actions["red"]; st.Available || !strings.Contains(st.Reason, "UREVO") {
		t.Fatalf("status without lights: %+v", st)
	}
	if err := a.LinkTrigger("red", "ann"); err == nil {
		t.Fatal("light action ran without lights")
	}

	dev := &litDev{fakeDev: fake}
	a.mu.Lock()
	a.dev = dev
	a.mu.Unlock()
	if s := a.Snapshot(); !s.Lights.Available || !s.Actions["red"].Available {
		t.Fatalf("with lights: %+v %+v", s.Lights, s.Actions["red"])
	}

	// The operator picks green; the strip is off, so it is turned on first.
	if err := a.SetLight(config.Light{Effect: 1, Color: "#00ff00"}); err != nil {
		t.Fatal(err)
	}
	if err := a.SetLight(config.Light{Effect: 9}); err == nil {
		t.Fatal("unknown effect accepted")
	}
	// A viewer's timed red goes back to the operator's green.
	if err := a.LinkTrigger("red", "ann"); err != nil {
		t.Fatal(err)
	}
	al := a.Snapshot().Alerts
	if len(al) != 1 || al[0].Kind != AlertLight || al[0].Text != "ann: Lights: red" {
		t.Fatalf("alert: %+v", al)
	}
	if len(fake.speed) != 0 {
		t.Fatalf("a light action moved the belt: %v", fake.speed)
	}
	waitFor(t, "the lights going back", func() bool {
		return strings.HasSuffix(dev.sent(), "1:00ff00") && strings.Contains(dev.sent(), "ff0000")
	})
	if got := dev.sent(); got != "strip on, 1:00ff00, 1:ff0000, 1:00ff00" {
		t.Fatalf("lights sent: %s", got)
	}
	if a.Snapshot().Lights.Color != "#00ff00" {
		t.Fatal("the operator's setting was overwritten by a viewer action")
	}

	// Viewer control off refuses it like any other action.
	a.SetViewerControl(false)
	if err := a.LinkTrigger("rainbow", "bob"); err == nil {
		t.Fatal("light action ran with viewer control off")
	}
	time.Sleep(10 * time.Millisecond)
}
