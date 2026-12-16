package core

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/diag"
)

// programRun is an interval program in progress. Guarded by App.mu.
type programRun struct {
	prog    config.Program
	step    int     // index into prog.Steps
	round   int     // rounds completed
	elapsed float64 // seconds of the current step, counted while moving
	applied bool    // the current step's targets have been sent
	last    time.Time
	// cooldown marks the cool-down; stopAtEnd stops the belt after it.
	cooldown, stopAtEnd bool
}

// ProgramStatus describes the running program for the panel and overlay.
type ProgramStatus struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Step   int    `json:"step"` // 1-based
	Steps  int    `json:"steps"`
	Round  int    `json:"round"`  // 1-based
	Rounds int    `json:"rounds"` // 0: until stopped
	// RemainingSec is what is left of the current step.
	RemainingSec float64 `json:"remainingSec"`
	// Waiting is true while the belt is halted; the step clock stands still.
	Waiting     bool    `json:"waiting"`
	SpeedKmh    float64 `json:"speedKmh"`
	InclinePct  float64 `json:"inclinePct"`
	SetIncline  bool    `json:"setIncline"`
	LockViewers bool    `json:"lockViewers"`
	// Cooldown is true for the cool-down rather than a saved program, and
	// StopAtEnd when the belt stops once it is over.
	Cooldown  bool `json:"cooldown"`
	StopAtEnd bool `json:"stopAtEnd"`
	// The step after this one; HasNext is false on the last step.
	HasNext        bool    `json:"hasNext"`
	NextSpeedKmh   float64 `json:"nextSpeedKmh"`
	NextInclinePct float64 `json:"nextInclinePct"`
}

func (a *App) beltMovingLocked() bool { return a.st.SpeedKmh >= 0.5 && !a.halted }

func (a *App) programStatusLocked() *ProgramStatus {
	p := a.program
	if p == nil {
		return nil
	}
	cur := p.prog.Steps[p.step]
	st := &ProgramStatus{
		ID: p.prog.ID, Name: p.prog.Name, Step: p.step + 1, Steps: len(p.prog.Steps),
		Round: p.round + 1, Rounds: p.prog.Rounds,
		RemainingSec: max(0, float64(cur.DurationSec)-p.elapsed), Waiting: !a.beltMovingLocked(),
		SpeedKmh: cur.SpeedKmh, InclinePct: cur.InclinePct,
		SetIncline: p.prog.SetIncline, LockViewers: p.prog.LockViewers,
		Cooldown: p.cooldown, StopAtEnd: p.stopAtEnd,
	}
	next := p.step + 1
	if next == len(p.prog.Steps) && (p.prog.Rounds == 0 || p.round+1 < p.prog.Rounds) {
		next = 0
	}
	if next < len(p.prog.Steps) {
		st.HasNext = true
		st.NextSpeedKmh, st.NextInclinePct = p.prog.Steps[next].SpeedKmh, p.prog.Steps[next].InclinePct
	}
	return st
}

// endProgramLocked stops the running program, if any, leaving the treadmill
// as it is.
func (a *App) endProgramLocked(message string) {
	if a.program == nil {
		return
	}
	a.logLocked(LogEntry{Platform: "program", User: "you", Action: a.program.prog.Name, OK: true, Message: message})
	a.program = nil
}

// StartProgram begins an interval program. It never starts the belt: while
// the belt is halted the program waits, and its clock runs only while the
// belt moves.
func (a *App) StartProgram(id string) error {
	var prog *config.Program
	for _, p := range a.Store.Get().Programs {
		if p.ID == id {
			prog = &p
			break
		}
	}
	switch {
	case prog == nil:
		return errors.New("program not found; save your programs first")
	case len(prog.Steps) == 0:
		return errors.New("this program has no steps")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.dev == nil {
		return errors.New("the treadmill is not connected")
	}
	a.endProgramLocked("replaced by another program")
	a.program = &programRun{prog: *prog, last: time.Now()}
	msg := "started"
	if !a.beltMovingLocked() {
		msg = "ready: it begins when you press Start"
	}
	a.logLocked(LogEntry{Platform: "program", User: "you", Action: prog.Name, OK: true, Message: msg})
	a.notifyLocked()
	return nil
}

// StopProgram ends the running program; the treadmill stays as it is.
func (a *App) StopProgram() {
	a.update(func(*State) { a.endProgramLocked("stopped") })
}

// SkipProgramStep moves on to the next step now.
func (a *App) SkipProgramStep() error {
	a.engine.cmdMu.Lock()
	defer a.engine.cmdMu.Unlock()
	a.mu.Lock()
	if a.program == nil {
		a.mu.Unlock()
		return errors.New("no program is running")
	}
	stop := a.advanceProgramLocked()
	a.notifyLocked()
	a.mu.Unlock()
	if stop {
		_ = a.beltCommandHeld("Stop treadmill", "program", "you")
	}
	return nil
}

// cooldownStep is about how long each step of the cool-down lasts.
const cooldownStep = 30

// StartCooldown eases the workout off: the speed steps down to the
// configured end speed and the incline to level, viewers are locked out, and
// at the end the belt stops (unless that is turned off).
func (a *App) StartCooldown() error {
	cd := a.Store.Get().Cooldown
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case a.dev == nil:
		return errors.New("the treadmill is not connected")
	case !a.beltMovingLocked():
		return errors.New("the belt is stopped; there is nothing to cool down from")
	}
	now := time.Now()
	speed, incline := a.st.SpeedKmh, a.st.InclinePct
	if t := a.engine.speed; t != nil && now.Sub(t.at) < targetFresh {
		speed = t.value
	}
	if t := a.engine.incline; t != nil && now.Sub(t.at) < targetFresh {
		incline = t.value
	}
	end := min(cd.EndSpeedKmh, speed) // never speed up to cool down
	n := max(1, int(math.Round(float64(cd.DurationSec)/cooldownStep)))
	prog := config.Program{
		ID: "cooldown", Name: "Cool-down", Rounds: 1, LockViewers: true,
		// Only ever lower the incline, and only on a machine that has one.
		SetIncline: a.engine.inclineSeen && incline > 0,
	}
	for i := 1; i <= n; i++ {
		f := float64(i) / float64(n)
		prog.Steps = append(prog.Steps, config.ProgramStep{
			DurationSec: max(5, cd.DurationSec/n),
			SpeedKmh:    math.Round((speed+(end-speed)*f)*10) / 10,
			InclinePct:  math.Round(max(incline, 0)*(1-f)*2) / 2,
		})
	}
	// Timed viewer effects end here; their undo would fight the cool-down.
	a.cancelRevertsLocked()
	a.endProgramLocked("replaced by the cool-down")
	a.program = &programRun{prog: prog, last: now, cooldown: true, stopAtEnd: cd.StopAtEnd}
	a.logLocked(LogEntry{Platform: "program", User: "you", Action: prog.Name, OK: true, Message: "started"})
	a.notifyLocked()
	return nil
}

// advanceProgramLocked moves to the next step, or ends the program after
// its last round. It reports whether the belt is to be stopped now.
func (a *App) advanceProgramLocked() (stop bool) {
	p := a.program
	p.step++
	p.elapsed, p.applied = 0, false
	if p.step < len(p.prog.Steps) {
		return false
	}
	p.step = 0
	p.round++
	if p.prog.Rounds > 0 && p.round >= p.prog.Rounds {
		a.endProgramLocked("finished")
		return p.stopAtEnd
	}
	return false
}

// programLoop drives the running program for as long as the app runs.
func (a *App) programLoop() {
	for range time.Tick(500 * time.Millisecond) {
		a.programTick()
	}
}

func (a *App) programTick() {
	a.engine.cmdMu.Lock()
	defer a.engine.cmdMu.Unlock()

	a.mu.Lock()
	p := a.program
	if p == nil {
		a.mu.Unlock()
		return
	}
	now := time.Now()
	dt := min(now.Sub(p.last).Seconds(), 2)
	p.last = now
	if !a.beltMovingLocked() {
		// Paused, stopped or not yet started: wait, and send the step's
		// targets afresh once the belt moves, since the treadmill resumes
		// at a speed of its own choosing.
		p.applied = false
		a.mu.Unlock()
		return
	}
	if p.applied {
		p.elapsed += dt
		if p.elapsed >= float64(p.prog.Steps[p.step].DurationSec) && a.advanceProgramLocked() {
			a.notifyLocked()
			a.mu.Unlock()
			_ = a.beltCommandHeld("Stop treadmill", "program", "you")
			return
		}
	}
	if a.program == nil || p.applied {
		a.notifyLocked()
		a.mu.Unlock()
		return
	}
	// A new step. Timed viewer effects still running ride on top of it, so
	// that their undo lands back on the step's own targets.
	step := p.prog.Steps[p.step]
	var speedOffset, inclineOffset float64
	for r := range a.engine.reverts {
		if r.undo.incline {
			inclineOffset -= r.undo.value
		} else {
			speedOffset -= r.undo.value
		}
	}
	gen := a.devGen
	p.applied = true
	a.notifyLocked()
	a.mu.Unlock()

	if _, err := a.apply(change{value: step.SpeedKmh + speedOffset, needMoving: true}, gen); err != nil && !atTarget(err) {
		diag.Printf("program: step %d speed: %v", p.step+1, err)
	}
	if p.prog.SetIncline {
		if _, err := a.apply(change{incline: true, value: step.InclinePct + inclineOffset}, gen); err != nil && !atTarget(err) {
			diag.Printf("program: step %d incline: %v", p.step+1, err)
		}
	}
}

// atTarget reports whether an apply error only means there was nothing to do.
func atTarget(err error) bool { return err.Error() == errAtLimit }

// ---- leaderboard ----

// hypeUser is the name hype train triggers are logged under.
const hypeUser = "Hype train"

// Leader is a viewer and how many of their actions ran this session.
type Leader struct {
	User  string `json:"user"`
	Count int    `json:"count"`
}

// leadersLocked returns the five viewers with the most actions.
func (a *App) leadersLocked() []Leader {
	out := make([]Leader, 0, len(a.leaders))
	for u, n := range a.leaders {
		out = append(out, Leader{u, n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].User < out[j].User
	})
	return out[:min(len(out), 5)]
}

// ---- commands for hotkeys ----

// RunCommand carries out a named operator command, as bound to a hotkey.
// Speed steps are a tenth of the display unit; incline steps half a percent.
func (a *App) RunCommand(cmd string) error {
	speedStep := 0.1
	if a.Store.Get().Units != "metric" {
		speedStep *= kmPerMile
	}
	switch cmd {
	case "start":
		return a.StartBelt()
	case "pause":
		return a.PauseBelt()
	case "stop":
		return a.StopBelt()
	case "speedUp":
		return a.NudgeSpeed(speedStep)
	case "speedDown":
		return a.NudgeSpeed(-speedStep)
	case "inclineUp":
		return a.NudgeIncline(0.5)
	case "inclineDown":
		return a.NudgeIncline(-0.5)
	case "cooldown":
		return a.StartCooldown()
	case "viewerControl":
		a.SetViewerControl(!a.Snapshot().ViewerControl)
		return nil
	case "overlay":
		return a.SetOverlayHidden(!a.Store.Get().OverlayHidden)
	}
	return fmt.Errorf("unknown command %q", cmd)
}
