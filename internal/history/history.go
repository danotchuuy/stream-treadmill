// Package history keeps a record of past treadmill sessions in history.json
// next to the settings file.
package history

import (
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// maxSessions bounds the file; the oldest sessions are dropped beyond it.
const maxSessions = 2000

// Session is one stretch of walking, from the first step after a reset (or
// after the app started) to the next reset (or the app closing).
type Session struct {
	// ID is the start time in Unix milliseconds.
	ID           int64     `json:"id"`
	Start        time.Time `json:"start"`
	End          time.Time `json:"end"`
	DistanceM    float64   `json:"distanceM"`
	MovingSec    float64   `json:"movingSec"`
	CaloriesKcal float64   `json:"caloriesKcal"`
	ElevationM   float64   `json:"elevationM"`
	AvgHeartRate int       `json:"avgHeartRate"` // 0 when there was no monitor
	MaxHeartRate int       `json:"maxHeartRate"`
	// Simulated sessions used the built-in simulator for some or all of it.
	Simulated bool `json:"simulated"`
	// Test sessions were walked with test mode on.
	Test bool `json:"test,omitempty"`
	// StravaID is the Strava activity this session was uploaded as; 0: none.
	StravaID int64 `json:"stravaId,omitempty"`
}

type Store struct {
	mu       sync.Mutex
	path     string // empty: memory only
	sessions []Session
}

// Open loads the history from dir. A missing file is an empty history. On any
// other error the returned store still works, starting empty, and the error
// says why the old history could not be read.
func Open(dir string) (*Store, error) {
	s := &Store{path: filepath.Join(dir, "history.json")}
	b, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &s.sessions)
	}
	if err != nil {
		// Keep the unreadable file rather than overwrite it on the next save.
		_ = os.Rename(s.path, s.path+".broken")
		s.sessions = nil
		return s, fmt.Errorf("session history could not be read and was set aside: %w", err)
	}
	return s, nil
}

func (s *Store) saveLocked() error {
	if s.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(s.sessions, "", " ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Upsert adds a session, or replaces the one with the same ID. A session in
// progress is saved this way again and again as it grows.
func (s *Store) Upsert(x Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.sessions, func(o Session) bool { return o.ID == x.ID })
	if i >= 0 {
		if x.StravaID == 0 { // a session saved again keeps its upload
			x.StravaID = s.sessions[i].StravaID
		}
		if s.sessions[i] == x {
			return nil
		}
		s.sessions[i] = x
	} else {
		s.sessions = append(s.sessions, x)
		if len(s.sessions) > maxSessions {
			s.sessions = s.sessions[len(s.sessions)-maxSessions:]
		}
	}
	return s.saveLocked()
}

// Delete removes one session.
func (s *Store) Delete(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions = slices.DeleteFunc(s.sessions, func(o Session) bool { return o.ID == id })
	if s.path != "" {
		_ = os.Remove(s.seriesPath(id))
	}
	return s.saveLocked()
}

// List returns the sessions, newest first.
func (s *Store) List() []Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Clone(s.sessions)
	slices.SortFunc(out, func(a, b Session) int { return b.Start.Compare(a.Start) })
	if out == nil {
		out = []Session{}
	}
	return out
}

// WriteCSV writes the history as a spreadsheet, newest first, with distances
// in both kilometres and miles.
func (s *Store) WriteCSV(w io.Writer) error {
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{
		"start", "end", "moving_minutes", "distance_km", "distance_mi", "avg_speed_kmh", "avg_speed_mph",
		"calories_kcal", "climb_m", "climb_ft", "avg_heart_rate", "max_heart_rate", "simulated", "test",
	})
	f := func(v float64, prec int) string { return fmt.Sprintf("%.*f", prec, v) }
	hr := func(v int) string {
		if v <= 0 {
			return ""
		}
		return fmt.Sprint(v)
	}
	for _, x := range s.List() {
		km := x.DistanceM / 1000
		var kmh float64
		if x.MovingSec > 0 {
			kmh = km / (x.MovingSec / 3600)
		}
		_ = cw.Write([]string{
			x.Start.Local().Format("2006-01-02 15:04"), x.End.Local().Format("2006-01-02 15:04"),
			f(x.MovingSec/60, 1), f(km, 3), f(km/1.609344, 3), f(kmh, 2), f(kmh/1.609344, 2),
			f(x.CaloriesKcal, 0), f(x.ElevationM, 1), f(x.ElevationM/0.3048, 0),
			hr(x.AvgHeartRate), hr(x.MaxHeartRate), fmt.Sprint(x.Simulated), fmt.Sprint(x.Test),
		})
	}
	cw.Flush()
	return cw.Error()
}

// Get returns one session.
func (s *Store) Get(id int64) (Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.sessions, func(o Session) bool { return o.ID == id })
	if i < 0 {
		return Session{}, false
	}
	return s.sessions[i], true
}

// Point is one reading within a session, taken every quarter minute of
// walking. The short JSON names keep the files small.
type Point struct {
	T          int64   `json:"t"` // Unix seconds
	DistanceM  float64 `json:"d"` // since the session began
	SpeedKmh   float64 `json:"s"`
	InclinePct float64 `json:"i"`
	HeartRate  int     `json:"h"` // 0: none
}

// Each session's readings live in their own file, so the main history file
// stays small however long the sessions are.
func (s *Store) seriesPath(id int64) string {
	return filepath.Join(filepath.Dir(s.path), "sessions", fmt.Sprintf("%d.json", id))
}

// SaveSeries stores a session's readings, replacing any saved before.
func (s *Store) SaveSeries(id int64, points []Point) error {
	if s.path == "" || len(points) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := s.seriesPath(id)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(points)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// Series returns a session's readings; empty when none were kept.
func (s *Store) Series(id int64) []Point {
	points := []Point{}
	if s.path == "" {
		return points
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if b, err := os.ReadFile(s.seriesPath(id)); err == nil {
		_ = json.Unmarshal(b, &points)
	}
	return points
}

// WriteTCX writes a session as a Training Center XML activity, which Strava,
// Garmin Connect and most training sites accept as an upload.
func WriteTCX(w io.Writer, x Session, points []Point) error {
	stamp := func(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }
	var b strings.Builder
	b.WriteString(xml.Header)
	b.WriteString(`<TrainingCenterDatabase xmlns="http://www.garmin.com/xmlschemas/TrainingCenterDatabase/v2" xmlns:ns3="http://www.garmin.com/xmlschemas/ActivityExtension/v2">` + "\n")
	// TCX knows only Running, Biking and Other; a walk is filed as Running
	// so that sites treat it as a foot activity with a pace.
	fmt.Fprintf(&b, " <Activities>\n  <Activity Sport=\"Running\">\n   <Id>%s</Id>\n", stamp(x.Start))
	fmt.Fprintf(&b, "   <Lap StartTime=\"%s\">\n", stamp(x.Start))
	fmt.Fprintf(&b, "    <TotalTimeSeconds>%.0f</TotalTimeSeconds>\n    <DistanceMeters>%.1f</DistanceMeters>\n", x.MovingSec, x.DistanceM)
	fmt.Fprintf(&b, "    <Calories>%.0f</Calories>\n", x.CaloriesKcal)
	if x.AvgHeartRate > 0 {
		fmt.Fprintf(&b, "    <AverageHeartRateBpm><Value>%d</Value></AverageHeartRateBpm>\n", x.AvgHeartRate)
		fmt.Fprintf(&b, "    <MaximumHeartRateBpm><Value>%d</Value></MaximumHeartRateBpm>\n", x.MaxHeartRate)
	}
	b.WriteString("    <Intensity>Active</Intensity>\n    <TriggerMethod>Manual</TriggerMethod>\n    <Track>\n")
	for _, p := range points {
		fmt.Fprintf(&b, "     <Trackpoint><Time>%s</Time><DistanceMeters>%.1f</DistanceMeters>", stamp(time.Unix(p.T, 0)), p.DistanceM)
		if p.HeartRate > 0 {
			fmt.Fprintf(&b, "<HeartRateBpm><Value>%d</Value></HeartRateBpm>", p.HeartRate)
		}
		fmt.Fprintf(&b, "<Extensions><ns3:TPX><ns3:Speed>%.3f</ns3:Speed></ns3:TPX></Extensions></Trackpoint>\n", p.SpeedKmh/3.6)
	}
	b.WriteString("    </Track>\n   </Lap>\n")
	b.WriteString("   <Notes>Treadmill session recorded by Stream Treadmill</Notes>\n")
	b.WriteString("  </Activity>\n </Activities>\n</TrainingCenterDatabase>\n")
	_, err := io.WriteString(w, b.String())
	return err
}

// SetStrava records the Strava activity a session was uploaded as.
func (s *Store) SetStrava(id, activityID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.sessions, func(o Session) bool { return o.ID == id })
	if i < 0 {
		return fmt.Errorf("session not found")
	}
	s.sessions[i].StravaID = activityID
	return s.saveLocked()
}

// Counts reports whether the session belongs in records, streaks and totals:
// simulated and test sessions do not.
func (x Session) Counts() bool { return !x.Simulated && !x.Test }

// Longest is the greatest distance of any real (not simulated) session
// other than the one with the given ID.
func (s *Store) Longest(exceptID int64) float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var best float64
	for _, x := range s.sessions {
		if x.ID != exceptID && x.Counts() {
			best = max(best, x.DistanceM)
		}
	}
	return best
}

// Best is a record and the session that holds it.
type Best struct {
	Value float64   `json:"value"`
	ID    int64     `json:"id"`
	Start time.Time `json:"start"`
}

// Records are personal bests and streaks over the real (not simulated)
// sessions. Days and weeks follow the local clock; weeks begin on Monday.
type Records struct {
	Sessions       int  `json:"sessions"`
	LongestM       Best `json:"longestM"`
	LongestSec     Best `json:"longestSec"`
	MostClimbM     Best `json:"mostClimbM"`
	MostCaloriesKc Best `json:"mostCaloriesKcal"`
	// BestWeekM is the most distance in one week, and BestWeekStart its Monday.
	BestWeekM     float64   `json:"bestWeekM"`
	BestWeekStart time.Time `json:"bestWeekStart"`
	ThisWeekM     float64   `json:"thisWeekM"`
	BestDayM      float64   `json:"bestDayM"`
	BestDay       time.Time `json:"bestDay"`
	// CurrentStreak counts the days in a row with a session, up to today,
	// or up to yesterday while today has none yet.
	CurrentStreak int `json:"currentStreak"`
	BestStreak    int `json:"bestStreak"`
}

func dayOf(t time.Time) time.Time {
	y, m, d := t.Local().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
}

func weekOf(t time.Time) time.Time {
	d := dayOf(t)
	return d.AddDate(0, 0, -((int(d.Weekday()) + 6) % 7))
}

// Records works out the personal bests as of now.
func (s *Store) Records(now time.Time) Records {
	var r Records
	days, weeks := map[time.Time]float64{}, map[time.Time]float64{}
	better := func(b *Best, v float64, x Session) {
		if v > b.Value {
			*b = Best{Value: v, ID: x.ID, Start: x.Start}
		}
	}
	for _, x := range s.List() {
		if !x.Counts() {
			continue
		}
		r.Sessions++
		better(&r.LongestM, x.DistanceM, x)
		better(&r.LongestSec, x.MovingSec, x)
		better(&r.MostClimbM, x.ElevationM, x)
		better(&r.MostCaloriesKc, x.CaloriesKcal, x)
		days[dayOf(x.Start)] += x.DistanceM
		weeks[weekOf(x.Start)] += x.DistanceM
	}
	for w, m := range weeks {
		if m > r.BestWeekM || (m == r.BestWeekM && w.Before(r.BestWeekStart)) {
			r.BestWeekM, r.BestWeekStart = m, w
		}
	}
	r.ThisWeekM = weeks[weekOf(now)]
	for d, m := range days {
		if m > r.BestDayM || (m == r.BestDayM && d.Before(r.BestDay)) {
			r.BestDayM, r.BestDay = m, d
		}
		// Count the streak that ends on this day.
		if _, more := days[dayOf(d.AddDate(0, 0, 1))]; more {
			continue
		}
		n := 0
		for c := d; ; c = dayOf(c.AddDate(0, 0, -1)) {
			if _, walked := days[c]; !walked {
				break
			}
			n++
		}
		r.BestStreak = max(r.BestStreak, n)
		if today := dayOf(now); d.Equal(today) || d.Equal(dayOf(today.AddDate(0, 0, -1))) {
			r.CurrentStreak = n
		}
	}
	return r
}
