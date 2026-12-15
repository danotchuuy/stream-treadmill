package core

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/treadmill"
	"github.com/danotchuuy/stream-treadmill/internal/urevo"
)

// AlertLight is the alert kind for a viewer changing the lights.
const AlertLight = "light"

const errNoLights = "the treadmill's lights cannot be controlled; connect it in UREVO mode"

// LightState is what the app knows about the treadmill's light strip.
type LightState struct {
	// Available: the connected treadmill's lights can be controlled.
	Available bool `json:"available"`
	// Strip and Beep say whether the strip and the key beep are on; Known
	// is false until the treadmill has reported them.
	Strip bool `json:"strip"`
	Beep  bool `json:"beep"`
	Known bool `json:"known"`
	// Effect and Color are what the app last set.
	Effect int    `json:"effect"`
	Color  string `json:"color"`
}

// ParseLight checks a light setting and returns its effect and colour.
func ParseLight(l config.Light) (effect, r, g, b byte, err error) {
	ok := false
	for _, e := range urevo.LightEffects {
		ok = ok || int(e) == l.Effect
	}
	if !ok {
		return 0, 0, 0, 0, errors.New("unknown light effect")
	}
	if l.Effect != int(urevo.LightColor) {
		return byte(l.Effect), 0, 0, 0, nil
	}
	if len(l.Color) != 7 || l.Color[0] != '#' {
		return 0, 0, 0, 0, errors.New("the light colour must look like #ff8800")
	}
	v, perr := strconv.ParseUint(l.Color[1:], 16, 32)
	if perr != nil {
		return 0, 0, 0, 0, errors.New("the light colour must look like #ff8800")
	}
	return byte(l.Effect), byte(v >> 16), byte(v >> 8), byte(v), nil
}

func (a *App) lights() (treadmill.Lights, int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	l, ok := a.dev.(treadmill.Lights)
	if a.dev == nil {
		return nil, 0, errors.New("the treadmill is not connected")
	}
	if !ok {
		return nil, 0, errors.New(errNoLights)
	}
	return l, a.devGen, nil
}

// sendLight sets the strip, turning it on first if it is switched off.
func sendLight(dev treadmill.Lights, l config.Light) error {
	effect, r, g, b, err := ParseLight(l)
	if err != nil {
		return err
	}
	if strip, _, known := dev.Switches(); known && !strip {
		if err := dev.SetLightStrip(true); err != nil {
			return err
		}
	}
	return dev.SetLight(effect, r, g, b)
}

// SetLight is the operator's light control. It also becomes what a timed
// viewer light action goes back to.
func (a *App) SetLight(l config.Light) error {
	dev, _, err := a.lights()
	if err != nil {
		return err
	}
	a.engine.cmdMu.Lock()
	defer a.engine.cmdMu.Unlock()
	if err := sendLight(dev, l); err != nil {
		return err
	}
	a.mu.Lock()
	a.cancelLightRevertLocked()
	a.mu.Unlock()
	err = a.Store.Update(func(c *config.Config) { c.Light = l })
	a.Notify()
	return err
}

// SetLightStrip and SetBeep turn the light strip and the key beep on or off.
func (a *App) SetLightStrip(on bool) error {
	return a.lightSwitch(func(l treadmill.Lights) error { return l.SetLightStrip(on) })
}

func (a *App) SetBeep(on bool) error {
	return a.lightSwitch(func(l treadmill.Lights) error { return l.SetBeep(on) })
}

func (a *App) lightSwitch(set func(treadmill.Lights) error) error {
	dev, _, err := a.lights()
	if err != nil {
		return err
	}
	a.engine.cmdMu.Lock()
	err = set(dev)
	a.engine.cmdMu.Unlock()
	a.Notify()
	return err
}

// lightRevert is the pending return of the lights after a timed action.
type lightRevert struct {
	timer *time.Timer
	back  config.Light // what the operator had chosen
}

func (a *App) cancelLightRevertLocked() {
	if a.lightBack != nil {
		a.lightBack.timer.Stop()
		a.lightBack = nil
	}
}

// runLight carries out a light action. The caller holds engine.cmdMu.
func (a *App) runLight(act config.Action, viewer bool, platform, user string) (Alert, error) {
	if viewer {
		if err := a.viewerCheck(act); err != nil {
			return Alert{}, err
		}
	}
	dev, gen, err := a.lights()
	if err != nil {
		return Alert{}, err
	}
	if err := sendLight(dev, act.Light); err != nil {
		return Alert{}, err
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if viewer {
		a.engine.lastAny, a.engine.lastBy[act.ID] = now, now
	}
	who := user
	switch {
	case platform == "test":
		who = "Test"
	case who == "":
		who = "Someone"
	}
	alert := Alert{
		AtMs: now.UnixMilli(), Kind: AlertLight, Text: fmt.Sprintf("%s: %s", who, act.Name),
		Platform: platform, User: user, Action: act.Name, DurationSec: act.DurationSec, Sound: act.Sound,
	}
	alert.ID = a.addAlertLocked(alert)

	// A timed action goes back to the operator's own setting, also when
	// another light action arrives before the first has run out.
	back := a.Store.Get().Light
	if a.lightBack != nil {
		back = a.lightBack.back
	}
	a.cancelLightRevertLocked()
	if act.DurationSec > 0 {
		r := &lightRevert{back: back}
		r.timer = time.AfterFunc(time.Duration(act.DurationSec)*time.Second, func() { a.fireLightRevert(r, gen, act.Name) })
		a.lightBack = r
	}
	return alert, nil
}

func (a *App) fireLightRevert(r *lightRevert, gen int, name string) {
	a.engine.cmdMu.Lock()
	defer a.engine.cmdMu.Unlock()
	a.mu.Lock()
	live := a.lightBack == r && gen == a.devGen
	if a.lightBack == r {
		a.lightBack = nil
	}
	dev, _ := a.dev.(treadmill.Lights)
	a.mu.Unlock()
	if !live || dev == nil {
		return
	}
	err := sendLight(dev, r.back)
	e := LogEntry{Platform: "timer", Action: name, OK: err == nil, Message: "effect ended"}
	if err != nil {
		e.Message = "could not put the lights back: " + err.Error()
	}
	a.update(func(*State) { a.logLocked(e) })
}
