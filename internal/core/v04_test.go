package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/history"
	"github.com/danotchuuy/stream-treadmill/internal/treadmill"
)

// chatLog collects what the app would have posted in chat.
type chatLog struct {
	mu   sync.Mutex
	said []string
}

func (c *chatLog) attach(a *App) {
	a.say = func(text string) {
		c.mu.Lock()
		c.said = append(c.said, text)
		c.mu.Unlock()
	}
	a.update(func(st *State) { st.Twitch.State = "connected" })
}

func (c *chatLog) all() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string{}, c.said...)
}

func TestCooldown(t *testing.T) {
	a, dev := newTestApp(t, 0)
	_ = a.Store.Update(func(c *config.Config) {
		c.Cooldown = config.Cooldown{DurationSec: 90, EndSpeedKmh: 3, StopAtEnd: true}
	})
	if a.StartCooldown() == nil {
		t.Fatal("cool-down started on a stopped belt")
	}
	a.mu.Lock()
	a.st.SpeedKmh, a.st.InclinePct, a.engine.inclineSeen = 4.5, 3, true
	a.mu.Unlock()
	a.SetViewerControl(true)
	if err := a.TestAction("timed"); err != nil { // a pending undo, to be dropped
		t.Fatal(err)
	}
	if err := a.RunCommand("cooldown"); err != nil {
		t.Fatal(err)
	}
	p := a.Snapshot().Program
	if p == nil || !p.Cooldown || !p.StopAtEnd || p.Steps != 3 || !p.LockViewers || !p.SetIncline {
		t.Fatalf("status: %+v", p)
	}
	a.mu.Lock()
	pending := len(a.engine.reverts)
	a.mu.Unlock()
	if pending != 0 {
		t.Fatal("timed viewer effects should end when the cool-down begins")
	}
	if st := a.Snapshot().Actions["up"]; st.Available {
		t.Fatal("viewers should be locked out during the cool-down")
	}
	tick := func(sec float64) {
		a.mu.Lock()
		if a.program != nil {
			a.program.elapsed += sec
			a.program.last = time.Now()
		}
		a.mu.Unlock()
		a.programTick()
	}
	dev.speed, dev.incline = nil, nil
	tick(0)
	tick(30)
	tick(30)
	// From 4.5 km/h and 5 % (3 plus the timed 2, capped at the limit of 4)
	// down to 3 km/h and level, in three steps.
	if got := dev.speed; len(got) != 3 || got[0] != 4 || got[1] != 3.5 || got[2] != 3 {
		t.Fatalf("speeds: %v", got)
	}
	if got := dev.incline; len(got) != 3 || got[2] != 0 || got[0] <= got[1] {
		t.Fatalf("inclines: %v", got)
	}
	if dev.stopped != 0 {
		t.Fatal("stopped before the cool-down was over")
	}
	tick(30)
	if dev.stopped != 1 || a.Snapshot().Program != nil {
		t.Fatalf("the belt should stop when the cool-down ends: stopped=%d", dev.stopped)
	}

	// Slower than the end speed already: hold, never speed up. And with
	// stopping turned off the belt keeps going.
	_ = a.Store.Update(func(c *config.Config) { c.Cooldown.StopAtEnd = false })
	a.mu.Lock()
	a.halted, a.engine.speed, a.engine.incline = false, nil, nil
	a.st.SpeedKmh, a.st.InclinePct = 2.5, 0
	a.mu.Unlock()
	if err := a.StartCooldown(); err != nil {
		t.Fatal(err)
	}
	if p := a.Snapshot().Program; p.SpeedKmh != 2.5 || p.SetIncline {
		t.Fatalf("slow cool-down: %+v", p)
	}
	for range 3 {
		_ = a.SkipProgramStep()
	}
	if dev.stopped != 1 || a.Snapshot().Program != nil {
		t.Fatalf("stop turned off: stopped=%d program=%v", dev.stopped, a.Snapshot().Program)
	}
}

func TestLinkTriggerAndAnnouncements(t *testing.T) {
	a, dev := newTestApp(t, 3)
	var chat chatLog
	chat.attach(a)
	_ = a.Store.Update(func(c *config.Config) { c.Units = "metric" })

	if a.LinkTrigger("up", "Bot") == nil {
		t.Fatal("a link must obey viewer control like any viewer action")
	}
	a.SetViewerControl(true)
	if a.LinkTrigger("nope", "") == nil {
		t.Fatal("unknown action ran")
	}
	if err := a.LinkTrigger("up", "Bot"); err != nil || len(dev.speed) != 1 {
		t.Fatalf("by id: %v %v", err, dev.speed)
	}
	if err := a.LinkTrigger(" timed ", ""); err != nil {
		t.Fatalf("by name: %v", err)
	}
	s := a.Snapshot()
	if s.Log[0].Platform != "link" || len(s.Leaders) != 1 || s.Leaders[0].User != "Bot" {
		t.Fatalf("log %+v leaders %+v", s.Log[0], s.Leaders)
	}
	time.Sleep(20 * time.Millisecond)
	if len(chat.all()) != 0 {
		t.Fatalf("announced with the option off: %v", chat.all())
	}

	_ = a.Store.Update(func(c *config.Config) { c.Chat.AnnounceActions = true })
	_ = a.LinkTrigger("up", "Bot")
	_ = a.TestAction("up") // the operator's own test is not announced
	a.mu.Lock()
	a.engine.incline = nil
	a.mu.Unlock()
	_ = a.LinkTrigger("timed", "")
	waitFor(t, "two announcements", func() bool { return len(chat.all()) >= 2 })
	got := strings.Join(chat.all(), "|")
	if !strings.Contains(got, "Bot used Speed Up: speed up 1.0 km/h.") || !strings.Contains(got, "Someone used Timed: incline up 2.0% for 1 seconds.") || len(chat.all()) != 2 {
		t.Fatalf("announcements: %q", got)
	}
}

func TestMilestonesGoalAndRecord(t *testing.T) {
	a, _ := newTestApp(t, 3)
	var chat chatLog
	chat.attach(a)
	_ = a.Store.Update(func(c *config.Config) {
		c.Units = "metric"
		c.Chat.AnnounceMilestones = true
		c.Overlay.GoalDistanceM, c.Overlay.GoalLabel = 1500, "Daily goal"
	})
	// An earlier real session of 1.2 km is the record to beat.
	old := time.Now().Add(-48 * time.Hour)
	_ = a.History.Upsert(history.Session{ID: old.UnixMilli(), Start: old, End: old.Add(time.Hour), DistanceM: 1200})
	_ = a.History.Upsert(history.Session{ID: 5, Start: old, DistanceM: 9000, Simulated: true})

	speed := 5.0
	walk := func(toM float64) {
		a.mu.Lock()
		a.lastSample = time.Now().Add(-time.Second)
		a.mu.Unlock()
		a.onSample(a.devGen, treadmill.Sample{SpeedKmh: &speed, DistanceM: &toM})
	}
	walk(0)
	walk(900)
	if n := len(a.Snapshot().Alerts); n != 0 {
		t.Fatalf("alerts too early: %d", n)
	}
	walk(1100) // first kilometre
	walk(1300) // past the old record
	walk(1600) // past the goal
	walk(2100) // second kilometre
	waitFor(t, "four announcements", func() bool { return len(chat.all()) >= 4 })
	got := strings.Join(chat.all(), "|")
	for _, want := range []string{"1 km walked this stream!", "2 km walked this stream!", "New record: longest session ever, past 1.20 km!", "Daily goal reached: 1.50 km!"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	if len(chat.all()) != 4 {
		t.Fatalf("each milestone should be announced once: %q", got)
	}
	var kinds []string
	for _, al := range a.Snapshot().Alerts {
		kinds = append(kinds, al.Kind)
	}
	if strings.Join(kinds, ",") != "record,goal" {
		t.Fatalf("overlay alerts: %v", kinds)
	}

	// A new session starts counting afresh, and a simulated one sets no record.
	a.ResetSession()
	a.mu.Lock()
	a.st.Treadmill.Simulated = true
	a.mu.Unlock()
	walk(2100)
	walk(5000)
	time.Sleep(20 * time.Millisecond)
	if got := strings.Join(chat.all()[4:], "|"); strings.Contains(got, "record") || !strings.Contains(got, "2 km walked") {
		t.Fatalf("second session: %q", got)
	}
}

func TestStravaUpload(t *testing.T) {
	var mu sync.Mutex
	var uploads, polls int
	var form map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/oauth/token":
			_ = r.ParseForm()
			if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "old-refresh" || r.Form.Get("client_secret") != "shh" {
				w.WriteHeader(400)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "fresh", "refresh_token": "new-refresh", "expires_at": time.Now().Add(6 * time.Hour).Unix()})
		case r.Header.Get("Authorization") != "Bearer fresh":
			w.WriteHeader(401)
		case r.Method == "POST" && r.URL.Path == "/api/v3/uploads":
			uploads++
			_ = r.ParseMultipartForm(1 << 20)
			form = map[string]string{}
			for k, v := range r.MultipartForm.Value {
				form[k] = v[0]
			}
			f, _, _ := r.FormFile("file")
			b := make([]byte, 1<<16)
			n, _ := f.Read(b)
			form["file"] = string(b[:n])
			if uploads == 2 {
				w.WriteHeader(400)
				_, _ = w.Write([]byte(`{"id_str":"8","error":"x.tcx duplicate of <a href='/activities/4242'>Treadmill walk</a>","status":"There was an error processing your activity.","activity_id":null}`))
				return
			}
			w.WriteHeader(201)
			_, _ = w.Write([]byte(`{"id_str":"7","error":null,"status":"Your activity is still being processed.","activity_id":null}`))
		case r.Method == "GET" && r.URL.Path == "/api/v3/uploads/7":
			polls++
			if polls < 2 {
				_, _ = w.Write([]byte(`{"id_str":"7","error":null,"status":"Your activity is still being processed.","activity_id":null}`))
				return
			}
			_, _ = w.Write([]byte(`{"id_str":"7","error":null,"status":"Your activity is ready.","activity_id":777}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	a, _ := newTestApp(t, 3)
	a.Strava.Site, a.Strava.PollEvery = srv.URL, time.Millisecond
	ctx := context.Background()
	t0 := time.Now().Add(-3 * time.Hour)
	done := history.Session{ID: t0.UnixMilli(), Start: t0, End: t0.Add(time.Hour), DistanceM: 3000, MovingSec: 3000}
	_ = a.History.Upsert(done)
	_ = a.History.SaveSeries(done.ID, []history.Point{{T: t0.Unix(), DistanceM: 10, SpeedKmh: 4}})

	if _, err := a.UploadSession(ctx, done.ID); err == nil {
		t.Fatal("uploaded without a sign-in")
	}
	_ = a.Store.Update(func(c *config.Config) {
		c.Strava.ClientID, c.Strava.ClientSecret, c.Strava.RefreshToken = "1", "shh", "old-refresh"
	})
	id, err := a.UploadSession(ctx, done.ID)
	if err != nil || id != 777 {
		t.Fatalf("upload: %d %v", id, err)
	}
	if form["sport_type"] != "Walk" || form["data_type"] != "tcx" || form["trainer"] != "1" || !strings.Contains(form["file"], "<DistanceMeters>3000.0</DistanceMeters>") {
		t.Fatalf("form: %v", form)
	}
	if got := a.Store.Get().Strava; got.RefreshToken != "new-refresh" || got.AccessToken != "fresh" {
		t.Fatalf("the rotated refresh token was not kept: %+v", got)
	}
	if x, _ := a.History.Get(done.ID); x.StravaID != 777 {
		t.Fatalf("history not marked: %+v", x)
	}
	// Saving the session again must not lose the mark, and a second upload
	// is answered from the history without asking Strava.
	_ = a.History.Upsert(done)
	if id, err := a.UploadSession(ctx, done.ID); err != nil || id != 777 || uploads != 1 {
		t.Fatalf("second upload: %d %v (%d requests)", id, err, uploads)
	}

	// A duplicate on Strava's side counts as uploaded, to that activity.
	// Automatic uploads take only real sessions from after they were turned on.
	t1 := t0.Add(time.Hour)
	_ = a.History.Upsert(history.Session{ID: t1.UnixMilli(), Start: t1, DistanceM: 800})
	_ = a.History.Upsert(history.Session{ID: 99, Start: t1.Add(time.Minute), DistanceM: 800, Simulated: true})
	_ = a.History.Upsert(history.Session{ID: 98, Start: t0.Add(-time.Hour), DistanceM: 800})
	_ = a.Store.Update(func(c *config.Config) { c.Strava.AutoUpload, c.Strava.AutoSince = true, t0.Add(30*time.Minute) })
	a.autoUpload()
	if x, _ := a.History.Get(t1.UnixMilli()); x.StravaID != 4242 || uploads != 2 {
		t.Fatalf("automatic upload: %+v after %d requests", x, uploads)
	}
}
