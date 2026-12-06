package core

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/ftms"
)

// targetFresh is how long a commanded target is trusted over telemetry. The
// belt takes a while to reach a new speed, and stacking a second change on
// the lagging telemetry value would lose the first one.
const targetFresh = 30 * time.Second

type target struct {
	value float64
	at    time.Time
}

// engine is the action bookkeeping. Its fields are guarded by App.mu, except
// cmdMu which serialises whole commands so they cannot interleave.
type engine struct {
	cmdMu       sync.Mutex
	lastAny     time.Time
	lastBy      map[string]time.Time
	speed       *target
	incline     *target
	inclineSeen bool // telemetry has reported an incline on this connection
	timers      map[*time.Timer]struct{}
}

func (e *engine) init() {
	e.lastBy = map[string]time.Time{}
	e.timers = map[*time.Timer]struct{}{}
}

// cancelReverts stops every pending timed undo.
func (e *engine) cancelReverts() {
	for t := range e.timers {
		t.Stop()
	}
	clear(e.timers)
}

func (e *engine) reset() {
	e.cancelReverts()
	e.speed, e.incline, e.inclineSeen = nil, nil, false
}

// clampTo limits v to the configured limits and, when the machine reported
// one, its own supported range.
func clampTo(v, lo, hi float64, dev ftms.Range) (float64, error) {
	if dev.Max > dev.Min {
		lo, hi = math.Max(lo, dev.Min), math.Min(hi, dev.Max)
	}
	if lo > hi {
		return 0, errors.New("the safety limits leave no allowed range; check Settings")
	}
	return math.Round(math.Max(lo, math.Min(hi, v))*100) / 100, nil
}

type change struct {
	incline bool    // false: speed
	delta   bool    // false: absolute
	value   float64 // km/h or percent
	// needMoving refuses speed changes while the belt is stopped, so nothing
	// but the person on the treadmill ever starts it.
	needMoving bool
}

// apply carries out one change against the connected treadmill and returns
// how much the target actually moved. gen < 0 means "whatever is connected".
func (a *App) apply(c change, gen int) (applied float64, err error) {
	limits := a.Store.Get().Limits

	a.mu.Lock()
	dev := a.dev
	if dev == nil || (gen >= 0 && gen != a.devGen) {
		a.mu.Unlock()
		return 0, errors.New("the treadmill is not connected")
	}
	gen = a.devGen
	info := dev.Info()
	now := time.Now()
	var base float64
	if c.incline {
		base = a.st.InclinePct
		if t := a.engine.incline; t != nil && (!a.engine.inclineSeen || now.Sub(t.at) < targetFresh) {
			base = t.value
		}
	} else {
		base = a.st.SpeedKmh
		if c.needMoving && base < 0.5 {
			a.mu.Unlock()
			return 0, errors.New("the belt is stopped")
		}
		if t := a.engine.speed; t != nil && now.Sub(t.at) < targetFresh {
			base = t.value
		}
	}
	a.mu.Unlock()

	want := c.value
	if c.delta {
		want += base
	}
	if c.incline {
		want, err = clampTo(want, limits.MinInclinePct, limits.MaxInclinePct, info.Incline)
	} else {
		want, err = clampTo(want, limits.MinSpeedKmh, limits.MaxSpeedKmh, info.Speed)
	}
	if err != nil {
		return 0, err
	}
	if math.Abs(want-base) < 0.05 {
		return 0, errors.New("already at the limit")
	}
	if c.incline {
		err = dev.SetIncline(want)
	} else {
		err = dev.SetSpeed(want)
	}
	if err != nil {
		return 0, err
	}

	a.mu.Lock()
	if gen == a.devGen {
		t := &target{value: want, at: time.Now()}
		if c.incline {
			a.engine.incline = t
		} else {
			a.engine.speed = t
		}
	}
	a.mu.Unlock()
	return want - base, nil
}

// SetSpeed and SetIncline are the operator's manual controls. They are still
// bounded by the safety limits.
func (a *App) SetSpeed(kmh float64) error {
	a.engine.cmdMu.Lock()
	defer a.engine.cmdMu.Unlock()
	_, err := a.apply(change{value: kmh}, -1)
	return err
}

func (a *App) SetIncline(pct float64) error {
	a.engine.cmdMu.Lock()
	defer a.engine.cmdMu.Unlock()
	_, err := a.apply(change{incline: true, value: pct}, -1)
	return err
}

// SetViewerControl arms or disarms viewer redemptions. Disarming also cancels
// pending timed undos, leaving the treadmill exactly as it is.
func (a *App) SetViewerControl(on bool) {
	a.update(func(st *State) {
		st.ViewerControl = on
		if !on {
			a.engine.cancelReverts()
		}
	})
}

func describe(act config.Action) (change, error) {
	c := change{value: act.Value, needMoving: true}
	switch act.Type {
	case config.SpeedDelta:
		c.delta = true
	case config.SpeedSet:
	case config.InclineDelta:
		c.incline, c.delta = true, true
	case config.InclineSet:
		c.incline = true
	default:
		return c, fmt.Errorf("unknown action type %q", act.Type)
	}
	return c, nil
}

// run executes an action. viewer is false for the operator's Test button,
// which skips the arming and cooldown checks but none of the safety ones.
func (a *App) run(act config.Action, viewer bool) error {
	a.engine.cmdMu.Lock()
	defer a.engine.cmdMu.Unlock()

	c, err := describe(act)
	if err != nil {
		return err
	}
	if viewer {
		limits := a.Store.Get().Limits
		now := time.Now()
		a.mu.Lock()
		switch {
		case !a.st.ViewerControl:
			err = errors.New("viewer control is off")
		case !act.Enabled:
			err = errors.New("this action is disabled")
		case now.Sub(a.engine.lastAny) < time.Duration(limits.CooldownSec)*time.Second:
			err = errors.New("on cooldown")
		case now.Sub(a.engine.lastBy[act.ID]) < time.Duration(act.CooldownSec)*time.Second:
			err = errors.New("this action is on cooldown")
		}
		a.mu.Unlock()
		if err != nil {
			return err
		}
	}

	applied, err := a.apply(c, -1)
	if err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if viewer {
		a.engine.lastAny = time.Now()
		a.engine.lastBy[act.ID] = a.engine.lastAny
	}
	if act.DurationSec > 0 {
		gen := a.devGen
		undo := change{incline: c.incline, delta: true, value: -applied}
		var t *time.Timer
		t = time.AfterFunc(time.Duration(act.DurationSec)*time.Second, func() {
			a.mu.Lock()
			_, live := a.engine.timers[t]
			delete(a.engine.timers, t)
			a.mu.Unlock()
			if !live {
				return
			}
			a.engine.cmdMu.Lock()
			_, err := a.apply(undo, gen)
			a.engine.cmdMu.Unlock()
			e := LogEntry{Platform: "timer", Action: act.Name, OK: err == nil, Message: "effect ended"}
			if err != nil {
				e.Message = "could not undo: " + err.Error()
			}
			a.update(func(*State) { a.logLocked(e) })
		})
		a.engine.timers[t] = struct{}{}
	}
	return nil
}

func (a *App) findAction(match func(config.Action) bool) (config.Action, bool) {
	for _, act := range a.Store.Get().Actions {
		if match(act) {
			return act, true
		}
	}
	return config.Action{}, false
}

// Redeem handles a reward redemption from a platform. matched is false when
// the reward is not one of ours, in which case nothing is logged or changed.
func (a *App) Redeem(platform, rewardID, title, user string) (matched, ok bool, msg string) {
	act, found := a.findAction(func(x config.Action) bool {
		id := x.TwitchRewardID
		if platform == "kick" {
			id = x.KickRewardID
		}
		if id != "" {
			return id == rewardID
		}
		return strings.EqualFold(strings.TrimSpace(x.Name), strings.TrimSpace(title))
	})
	if !found {
		return false, false, ""
	}
	return true, a.runLogged(act, true, platform, user) == nil, ""
}

// TestAction runs an action from the control panel.
func (a *App) TestAction(id string) error {
	act, found := a.findAction(func(x config.Action) bool { return x.ID == id })
	if !found {
		return errors.New("action not found; save your actions first")
	}
	return a.runLogged(act, false, "test", "you")
}

func (a *App) runLogged(act config.Action, viewer bool, platform, user string) error {
	err := a.run(act, viewer)
	e := LogEntry{Platform: platform, User: user, Action: act.Name, OK: err == nil, Message: "done"}
	if err != nil {
		e.Message = err.Error()
	}
	a.update(func(*State) { a.logLocked(e) })
	return err
}
