package core

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/diag"
	"github.com/danotchuuy/stream-treadmill/internal/history"
)

// kcalPerSecond estimates energy use from the ACSM walking and running
// equations: oxygen uptake from speed and grade, then 5 kcal per litre.
// It is the gross figure, resting metabolism included, like most treadmills
// show. Downhill grades are treated as level.
func kcalPerSecond(speedKmh, inclinePct, weightKg float64) float64 {
	if speedKmh < 0.5 || weightKg <= 0 {
		return 0
	}
	v := speedKmh * 1000 / 60 // metres per minute
	grade := math.Max(inclinePct, 0) / 100
	vo2 := 3.5 + 0.1*v + 1.8*v*grade // ml/kg/min, walking
	if speedKmh >= 7 {
		vo2 = 3.5 + 0.2*v + 0.9*v*grade // running
	}
	return vo2 * weightKg / 200 / 60
}

// heartRateZone is the usual five-zone split by percentage of maximum heart
// rate: under 60 %, 60s, 70s, 80s, and 90 % or more.
func heartRateZone(bpm, maxBPM int) int {
	if bpm <= 0 || maxBPM <= 0 {
		return 0
	}
	pct := float64(bpm) / float64(maxBPM)
	switch {
	case pct < 0.6:
		return 1
	case pct < 0.7:
		return 2
	case pct < 0.8:
		return 3
	case pct < 0.9:
		return 4
	}
	return 5
}

// ---- heart rate guard ----

// The guard trips once the heart rate has been at or over the limit for
// guardTrip, and clears once it has been guardMargin under it for guardClear.
var (
	guardTrip  = 5 * time.Second
	guardClear = 20 * time.Second
)

const guardMargin = 5

// setHeartRateLocked records a heart rate reading (0: none) and runs the
// guard. limit is the configured heart rate limit; 0 turns the guard off.
func (a *App) setHeartRateLocked(bpm, limit int) {
	a.st.HeartRate = bpm
	now := time.Now()
	if limit <= 0 || bpm <= 0 {
		// Without a limit or a reading there is nothing to guard on.
		a.hrAbove, a.hrBelow = time.Time{}, time.Time{}
		if a.st.HRGuard {
			a.st.HRGuard = false
			a.logLocked(LogEntry{Platform: "safety", Action: "Heart rate guard", OK: true, Message: "cleared: no heart rate or no limit"})
		}
		return
	}
	if !a.st.HRGuard {
		switch {
		case bpm < limit:
			a.hrAbove = time.Time{}
		case a.hrAbove.IsZero():
			a.hrAbove = now
		case now.Sub(a.hrAbove) >= guardTrip:
			a.st.HRGuard, a.hrBelow = true, time.Time{}
			a.logLocked(LogEntry{
				Platform: "safety", Action: "Heart rate guard",
				Message: fmt.Sprintf("heart rate %d reached your limit of %d; viewers cannot make it harder", bpm, limit),
			})
			// Undo right away whatever viewers made harder for a while.
			for r := range a.engine.reverts {
				if r.harder {
					r.timer.Stop()
					go a.fireRevert(r, "ended early: heart rate limit")
				}
			}
		}
		return
	}
	switch {
	case bpm > limit-guardMargin:
		a.hrBelow = time.Time{}
	case a.hrBelow.IsZero():
		a.hrBelow = now
	case now.Sub(a.hrBelow) >= guardClear:
		a.st.HRGuard, a.hrAbove = false, time.Time{}
		a.logLocked(LogEntry{Platform: "safety", Action: "Heart rate guard", OK: true, Message: fmt.Sprintf("cleared: heart rate back to %d", bpm)})
	}
}

// ---- overlay alerts ----

// Alert announces a viewer action on the overlay. Times are Unix
// milliseconds, to compare against the overlay page's own clock.
type Alert struct {
	ID   int64 `json:"id"`
	AtMs int64 `json:"atMs"`
	// Kind is empty for a viewer action. For a goal or record alert, Text
	// is the whole announcement and the fields below are unused.
	Kind string `json:"kind"`
	Text string `json:"text"`
	// Sound is the action's own sound setting; see config.Action.Sound.
	Sound string `json:"sound"`
	// EndsMs is when a timed effect is undone; 0 for a lasting change. It
	// moves up to "now" when the effect is cancelled or ended early.
	EndsMs   int64  `json:"endsMs"`
	Platform string `json:"platform"`
	User     string `json:"user"`
	Action   string `json:"action"`
	// Incline says what changed (false: speed), and Applied by how much,
	// in percent or km/h.
	Incline     bool    `json:"incline"`
	Applied     float64 `json:"applied"`
	DurationSec int     `json:"durationSec"`
}

func (a *App) addAlertLocked(al Alert) int64 {
	a.alertSeq++
	al.ID = a.alertSeq
	a.st.Alerts = append(a.st.Alerts, al)
	if n := len(a.st.Alerts); n > 5 {
		a.st.Alerts = append([]Alert{}, a.st.Alerts[n-5:]...)
	}
	return al.ID
}

// ---- session history ----

// sessionStats is what a session needs beyond the totals already in State.
type sessionStats struct {
	start, end    time.Time
	hrSum, hrSec  float64 // heart rate integrated over moving time
	maxHR         int
	simulated     bool
	test          bool // walked with test mode on
	savedDistance float64
	// series is a reading every seriesGap of moving time, for the charts
	// and the activity file export.
	series    []history.Point
	lastPoint time.Time
	// For milestones: whole miles or kilometres passed, the goal already
	// announced, and the longest earlier session, to notice a new record.
	units      int
	goalDone   float64
	best       float64
	bestKnown  bool
	recordDone bool
}

const (
	seriesGap = 15 * time.Second
	seriesMax = 6000 // a day and a bit of walking
)

func (s *sessionStats) recordLocked(now time.Time, st *State) {
	if now.Sub(s.lastPoint) < seriesGap || len(s.series) >= seriesMax {
		return
	}
	s.lastPoint = now
	s.series = append(s.series, history.Point{
		T: now.Unix(), DistanceM: math.Round(st.DistanceM*10) / 10, SpeedKmh: st.SpeedKmh,
		InclinePct: st.InclinePct, HeartRate: st.HeartRate,
	})
}

func (s *sessionStats) addLocked(now time.Time, dt float64, bpm int, simulated, test bool) {
	if s.start.IsZero() {
		s.start = now.Add(-time.Duration(dt * float64(time.Second)))
	}
	s.end = now
	s.simulated = s.simulated || simulated
	s.test = s.test || test
	if bpm > 0 {
		s.hrSum += float64(bpm) * dt
		s.hrSec += dt
		s.maxHR = max(s.maxHR, bpm)
	}
}

// minSessionM keeps a few test steps out of the history.
const minSessionM = 50

// saveSession writes the session in progress to the history. It is called
// every half minute and when the session ends, replacing the same entry.
func (a *App) saveSession() {
	a.mu.Lock()
	s := a.sess
	rec := history.Session{
		ID: s.start.UnixMilli(), Start: s.start, End: s.end,
		DistanceM: a.st.DistanceM, MovingSec: a.st.MovingSec,
		CaloriesKcal: a.st.CaloriesKcal, ElevationM: a.st.ElevationM,
		MaxHeartRate: s.maxHR, Simulated: s.simulated, Test: s.test,
	}
	if s.hrSec > 0 {
		rec.AvgHeartRate = int(math.Round(s.hrSum / s.hrSec))
	}
	skip := s.start.IsZero() || rec.DistanceM < minSessionM || rec.DistanceM == s.savedDistance
	a.sess.savedDistance = rec.DistanceM
	series := slices.Clone(s.series)
	a.mu.Unlock()
	if skip || a.History == nil {
		return
	}
	if err := a.History.Upsert(rec); err != nil {
		diag.Printf("history: could not save: %v", err)
	}
	if err := a.History.SaveSeries(rec.ID, series); err != nil {
		diag.Printf("history: could not save the session's readings: %v", err)
	}
}
