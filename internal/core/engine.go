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
	"github.com/danotchuuy/stream-treadmill/internal/treadmill"
)

// targetFresh is how long a commanded target is trusted over telemetry. The
// belt takes a while to reach a new speed, and stacking a second change on
// the lagging telemetry value would lose the first one.
const targetFresh = 30 * time.Second

const cooldownGrace = 3 * time.Second

// errAtLimit is the refusal for a change that would change nothing.
const errAtLimit = "already at the limit"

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
	reverts     map[*revert]struct{}
}

// revert is a pending timed undo of an action.
type revert struct {
	timer   *time.Timer
	undo    change
	gen     int
	name    string
	harder  bool // the action raised the speed or the incline
	alertID int64
}

func (e *engine) init() {
	e.lastBy = map[string]time.Time{}
	e.reverts = map[*revert]struct{}{}
}

// cancelRevertsLocked drops every pending timed undo, leaving the treadmill
// as it is, and ends the matching countdowns on the overlay.
func (a *App) cancelRevertsLocked() {
	for r := range a.engine.reverts {
		r.timer.Stop()
	}
	clear(a.engine.reverts)
	now := time.Now().UnixMilli()
	for i := range a.st.Alerts {
		if a.st.Alerts[i].EndsMs > now {
			a.st.Alerts[i].EndsMs = now
		}
	}
}

func (e *engine) reset() {
	e.speed, e.incline, e.inclineSeen = nil, nil, false
}

// fireRevert carries out a timed undo, when its time is up or early because
// the heart rate guard tripped. It does nothing if the undo was cancelled.
func (a *App) fireRevert(r *revert, message string) {
	a.mu.Lock()
	_, live := a.engine.reverts[r]
	delete(a.engine.reverts, r)
	a.mu.Unlock()
	if !live {
		return
	}
	a.engine.cmdMu.Lock()
	_, err := a.apply(r.undo, r.gen)
	a.engine.cmdMu.Unlock()
	e := LogEntry{Platform: "timer", Action: r.name, OK: err == nil, Message: message}
	if err != nil {
		e.Message = "could not undo: " + err.Error()
	}
	a.update(func(st *State) {
		now := time.Now().UnixMilli()
		for i := range st.Alerts {
			if st.Alerts[i].ID == r.alertID && st.Alerts[i].EndsMs > now {
				st.Alerts[i].EndsMs = now
			}
		}
		a.logLocked(e)
	})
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
	// guarded changes are refused while the heart rate guard is tripped, if
	// they would make the workout harder. Viewer actions are guarded; the
	// operator's own controls and timed undos are not.
	guarded bool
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
	base, want, err := a.planLocked(c, limits, dev.Info())
	a.mu.Unlock()
	if err != nil {
		return 0, err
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

// planLocked works out what a change would do right now: the value it starts
// from, the value it would command, or why it cannot run. It has no side
// effects, so it also decides whether a reward should be offered to viewers.
func (a *App) planLocked(c change, limits config.Limits, info treadmill.Info) (base, want float64, err error) {
	now := time.Now()
	// Viewer actions and all speed changes need a moving belt, so nothing
	// moves a belt the operator has paused or stopped. Only the operator's
	// own incline controls are exempt.
	// "Halted" covers the seconds a belt takes to slow down after Pause or
	// Stop, when its speed still reads as moving.
	if c.needMoving && (a.st.SpeedKmh < 0.5 || a.halted) {
		return 0, 0, errors.New("the belt is stopped; press Start first")
	}
	if c.incline {
		base = a.st.InclinePct
		if t := a.engine.incline; t != nil && (!a.engine.inclineSeen || now.Sub(t.at) < targetFresh) {
			base = t.value
		}
	} else {
		base = a.st.SpeedKmh
		if t := a.engine.speed; t != nil && now.Sub(t.at) < targetFresh {
			base = t.value
		}
	}
	want = c.value
	if c.delta {
		want += base
	}
	if c.incline {
		want, err = clampTo(want, limits.MinInclinePct, limits.MaxInclinePct, info.Incline)
	} else {
		want, err = clampTo(want, limits.MinSpeedKmh, limits.MaxSpeedKmh, info.Speed)
	}
	if err != nil {
		return 0, 0, err
	}
	if math.Abs(want-base) < 0.05 {
		return 0, 0, errors.New(errAtLimit)
	}
	if c.guarded && a.st.HRGuard && want > base {
		return 0, 0, errors.New("your heart rate is above the limit")
	}
	return base, want, nil
}

// SetSpeed and SetIncline are the operator's manual controls. They are still
// bounded by the safety limits. Speed changes need a moving belt: Start is
// the only thing that sets a halted belt in motion.
func (a *App) SetSpeed(kmh float64) error {
	a.engine.cmdMu.Lock()
	defer a.engine.cmdMu.Unlock()
	_, err := a.apply(change{value: kmh, needMoving: true}, -1)
	return err
}

func (a *App) SetIncline(pct float64) error {
	a.engine.cmdMu.Lock()
	defer a.engine.cmdMu.Unlock()
	_, err := a.apply(change{incline: true, value: pct}, -1)
	return err
}

// NudgeSpeed and NudgeIncline change the operator's target by a relative
// amount. Unlike adding to the displayed value, repeated presses stack even
// while the belt is still catching up with the previous one.
func (a *App) NudgeSpeed(deltaKmh float64) error {
	a.engine.cmdMu.Lock()
	defer a.engine.cmdMu.Unlock()
	_, err := a.apply(change{delta: true, value: deltaKmh, needMoving: true}, -1)
	return err
}

func (a *App) NudgeIncline(deltaPct float64) error {
	a.engine.cmdMu.Lock()
	defer a.engine.cmdMu.Unlock()
	_, err := a.apply(change{incline: true, delta: true, value: deltaPct}, -1)
	return err
}

// StartBelt, PauseBelt and StopBelt are operator-only controls; no viewer
// action can reach them. Pausing and stopping also cancel pending timed
// undos, so nothing changes a belt the operator has just halted.
func (a *App) StartBelt() error { return a.beltCommand("Start treadmill") }

func (a *App) PauseBelt() error { return a.beltCommand("Pause treadmill") }

func (a *App) StopBelt() error { return a.beltCommand("Stop treadmill") }

func (a *App) beltCommand(name string) error {
	a.engine.cmdMu.Lock()
	defer a.engine.cmdMu.Unlock()
	return a.beltCommandHeld(name, "panel", "you")
}

// beltCommandHeld is beltCommand for callers that hold engine.cmdMu.
func (a *App) beltCommandHeld(name, platform, user string) error {
	a.mu.Lock()
	dev := a.dev
	if name != "Start treadmill" {
		a.cancelRevertsLocked()
	}
	a.engine.speed = nil // the treadmill picks its own speed from here
	if name == "Stop treadmill" {
		a.endProgramLocked("ended: the belt was stopped")
	}
	a.mu.Unlock()

	err := errors.New("the treadmill is not connected")
	if dev != nil {
		switch name {
		case "Start treadmill":
			err = dev.Start()
		case "Pause treadmill":
			err = dev.Pause()
		default:
			err = dev.Stop()
		}
	}
	e := LogEntry{Platform: platform, User: user, Action: name, OK: err == nil, Message: "done"}
	if err != nil {
		e.Message = err.Error()
	}
	a.update(func(st *State) {
		if err == nil {
			st.Paused = name == "Pause treadmill"
			a.halted, a.haltSettled = name != "Start treadmill", false
		}
		a.logLocked(e)
	})
	return err
}

// SetViewerControl arms or disarms viewer redemptions. Disarming also cancels
// pending timed undos, leaving the treadmill exactly as it is.
func (a *App) SetViewerControl(on bool) {
	a.update(func(st *State) {
		st.ViewerControl = on
		if !on {
			a.cancelRevertsLocked()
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
func (a *App) run(act config.Action, viewer bool, platform, user string) (Alert, error) {
	a.engine.cmdMu.Lock()
	defer a.engine.cmdMu.Unlock()

	if act.Type == config.LightSet {
		return a.runLight(act, viewer, platform, user)
	}
	c, err := describe(act)
	if err != nil {
		return Alert{}, err
	}
	c.guarded = viewer
	if viewer {
		if err := a.viewerCheck(act); err != nil {
			return Alert{}, err
		}
	}

	applied, err := a.apply(c, -1)
	if err != nil {
		return Alert{}, err
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if viewer {
		a.engine.lastAny = time.Now()
		a.engine.lastBy[act.ID] = a.engine.lastAny
	}
	now := time.Now()
	alert := Alert{
		AtMs: now.UnixMilli(), Platform: platform, User: user, Action: act.Name,
		Incline: c.incline, Applied: applied, DurationSec: act.DurationSec, Sound: act.Sound,
	}
	if act.DurationSec > 0 {
		d := time.Duration(act.DurationSec) * time.Second
		alert.EndsMs = now.Add(d).UnixMilli()
	}
	alert.ID = a.addAlertLocked(alert)
	if act.DurationSec > 0 {
		r := &revert{
			// needMoving: an undo must never restart a belt stopped meanwhile.
			undo: change{incline: c.incline, delta: true, value: -applied, needMoving: true},
			gen:  a.devGen, name: act.Name, harder: applied > 0, alertID: alert.ID,
		}
		r.timer = time.AfterFunc(time.Duration(act.DurationSec)*time.Second, func() { a.fireRevert(r, "effect ended") })
		a.engine.reverts[r] = struct{}{}
	}
	return alert, nil
}

// viewerCheck refuses a viewer's action while viewers have no say or the
// action is cooling down.
func (a *App) viewerCheck(act config.Action) (err error) {
	limits := a.Store.Get().Limits
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case !a.st.ViewerControl:
		err = errors.New("viewer control is off")
	case !act.Enabled:
		err = errors.New("this action is disabled")
	case a.program != nil && a.program.prog.LockViewers:
		err = errors.New("a workout program is running")
	case now.Sub(a.engine.lastAny) < time.Duration(limits.CooldownSec)*time.Second:
		err = errors.New("on cooldown")
	// Twitch enforces the same cooldown itself, timed from the redemption
	// rather than from when it reached us, so allow for that delay.
	case now.Sub(a.engine.lastBy[act.ID]) < time.Duration(act.CooldownSec)*time.Second-cooldownGrace:
		err = errors.New("this action is on cooldown")
	}
	return err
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
	alert, err := a.run(act, viewer, platform, user)
	e := LogEntry{Platform: platform, User: user, Action: act.Name, OK: err == nil, Message: "done"}
	if err != nil {
		e.Message = err.Error()
	}
	a.update(func(*State) {
		a.logLocked(e)
		if viewer && err == nil && user != "" && user != "Anonymous" && user != hypeUser {
			a.leaders[user]++
		}
		if viewer && err == nil {
			a.announceActionLocked(alert)
		}
	})
	return err
}

// LinkTrigger runs an action for a trigger link, under the same rules as a
// reward redemption. The action is found by ID, or failing that by name.
func (a *App) LinkTrigger(action, user string) error {
	act, found := a.findAction(func(x config.Action) bool { return x.ID == action })
	if !found {
		act, found = a.findAction(func(x config.Action) bool {
			return strings.EqualFold(strings.TrimSpace(x.Name), strings.TrimSpace(action))
		})
	}
	if !found {
		return errors.New("action not found")
	}
	if user = strings.TrimSpace(user); len(user) > 40 {
		user = user[:40]
	}
	return a.runLogged(act, true, "link", user)
}
