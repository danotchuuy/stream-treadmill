package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/core"
	"github.com/danotchuuy/stream-treadmill/internal/history"
)

func TestGuardAndRoutes(t *testing.T) {
	store, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Port: 47821, App: core.New(store, "http://localhost:47821/api"), Assets: fstest.MapFS{
		"index.html":   {Data: []byte("panel")},
		"overlay.html": {Data: []byte("overlay")},
	}}
	h := s.Handler()

	do := func(method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:47821"+path, strings.NewReader(body))
		for k, v := range hdr {
			if k == "Host" {
				r.Host = v
			} else {
				r.Header.Set(k, v)
			}
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	json := map[string]string{"Content-Type": "application/json"}

	cases := []struct {
		name         string
		method, path string
		body         string
		hdr          map[string]string
		want         int
	}{
		{"panel", "GET", "/", "", nil, 200},
		{"overlay", "GET", "/overlay", "", nil, 200},
		{"state", "GET", "/api/state", "", nil, 200},
		{"foreign origin", "GET", "/api/state", "", map[string]string{"Origin": "https://evil.example"}, 403},
		{"dns rebinding", "GET", "/api/state", "", map[string]string{"Host": "evil.example"}, 403},
		{"desktop window origin", "GET", "/api/state", "", map[string]string{"Origin": "http://wails.localhost"}, 200},
		{"form post", "POST", "/api/viewer-control", "enabled=true", map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, 415},
		{"json post", "POST", "/api/viewer-control", `{"enabled":true}`, json, 200},
		{"bad limits", "PUT", "/api/config", `{"units":"metric","limits":{"minSpeedKmh":5,"maxSpeedKmh":2}}`, json, 400},
		{"history", "GET", "/api/history", "", nil, 200},
		{"history csv", "GET", "/api/history.csv", "", nil, 200},
		{"history delete", "POST", "/api/history/delete", `{"id":1}`, json, 200},
		{"autostart", "GET", "/api/autostart", "", nil, 200},
		{"no window to show", "POST", "/api/window/show", `{}`, json, 400},
	}
	for _, c := range cases {
		if got := do(c.method, c.path, c.body, c.hdr).Code; got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}

	// Overlay style is validated: a config round-trips, a bad colour does not.
	cfg := do("GET", "/api/config", "", nil).Body.String()
	if got := do("PUT", "/api/config", cfg, json).Code; got != 200 {
		t.Errorf("saving the unchanged config: got %d", got)
	}
	bad := strings.Replace(cfg, `"textColor":"#ffffff"`, `"textColor":"red;}body{display:none"`, 1)
	if bad == cfg || do("PUT", "/api/config", bad, json).Code != 400 {
		t.Error("an invalid overlay colour was accepted")
	}

	for _, bad := range []string{
		strings.Replace(cfg, `"heartRateLimit":0`, `"heartRateLimit":20`, 1),
		strings.Replace(cfg, `"weightKg":75`, `"weightKg":0`, 1),
		strings.Replace(cfg, `"goalDistanceM":0`, `"goalDistanceM":-5`, 1),
	} {
		if bad == cfg || do("PUT", "/api/config", bad, json).Code != 400 {
			t.Errorf("an invalid setting was accepted: %.80s", bad)
		}
	}

	for _, bad := range []string{
		strings.Replace(cfg, `"alertSound":"off"`, `"alertSound":"loud"`, 1),
		strings.Replace(cfg, `"hotkeys":{}`, `"hotkeys":{"stop":"S"}`, 1),
		strings.Replace(cfg, `"hotkeys":{}`, `"hotkeys":{"explode":"Ctrl+Alt+S"}`, 1),
		strings.Replace(cfg, `"rounds":4`, `"rounds":-1`, 1),
		strings.Replace(cfg, `"durationSec":180`, `"durationSec":1`, 1),
	} {
		if bad == cfg || do("PUT", "/api/config", bad, json).Code != 400 {
			t.Errorf("an invalid setting was accepted: %.80s", bad)
		}
	}
	withKey := strings.Replace(cfg, `"hotkeys":{}`, `"hotkeys":{"stop":"Ctrl+Alt+S"}`, 1)
	if do("PUT", "/api/config", withKey, json).Code != 200 || store.Get().Hotkeys["stop"] != "Ctrl+Alt+S" {
		t.Error("a valid hotkey was not saved")
	}

	// A backup carries settings and history but no credentials, and restores.
	_ = store.Update(func(c *config.Config) {
		c.Kick.ClientSecret, c.Twitch.AccessToken, c.Twitch.ClientID = "s3cret", "t0ken", "public-id"
		c.Units = "metric"
	})
	sess := history.Session{ID: 42, Start: time.Unix(1700000000, 0), End: time.Unix(1700003600, 0), DistanceM: 5000, MovingSec: 3600, AvgHeartRate: 120, MaxHeartRate: 140}
	_ = s.App.History.Upsert(sess)
	_ = s.App.History.SaveSeries(42, []history.Point{{T: 1700000000, DistanceM: 10, SpeedKmh: 5, HeartRate: 118}})
	s.App.RestoreTotal(12345)
	backup := do("GET", "/api/backup", "", nil).Body.String()
	if strings.Contains(backup, "s3cret") || strings.Contains(backup, "t0ken") || !strings.Contains(backup, "public-id") {
		t.Fatal("backup must hold the application ID but no secrets")
	}
	_ = store.Update(func(c *config.Config) { c.Units, c.Hotkeys = "imperial", nil })
	_ = s.App.History.Delete(42)
	s.App.RestoreTotal(0)
	if w := do("POST", "/api/restore", backup, json); w.Code != 200 {
		t.Fatalf("restore: %d %s", w.Code, w.Body)
	}
	got := store.Get()
	if got.Units != "metric" || got.Hotkeys["stop"] != "Ctrl+Alt+S" || got.TotalDistanceM != 12345 || got.Twitch.AccessToken != "t0ken" || got.Kick.ClientSecret != "s3cret" {
		t.Errorf("restore lost settings or sign-ins: %+v", got)
	}
	if x, ok := s.App.History.Get(42); !ok || x.DistanceM != 5000 || len(s.App.History.Series(42)) != 1 {
		t.Error("restore did not bring the session back")
	}
	if do("POST", "/api/restore", `{"app":"something-else","version":1}`, json).Code != 400 {
		t.Error("a foreign file was accepted as a backup")
	}
	tcx := do("GET", "/api/history/42/activity.tcx", "", nil)
	if tcx.Code != 200 || !strings.Contains(tcx.Body.String(), "<DistanceMeters>5000.0</DistanceMeters>") || !strings.Contains(tcx.Body.String(), "<Value>118</Value>") {
		t.Errorf("activity file: %d %s", tcx.Code, tcx.Body)
	}
	if do("GET", "/api/history/42/series", "", nil).Code != 200 || do("GET", "/api/history/7/series", "", nil).Code != 400 {
		t.Error("series endpoint")
	}
	for _, path := range []string{"/api/program/stop", "/api/devices/retry"} {
		if got := do("POST", path, `{"enabled":true}`, json).Code; got != 200 {
			t.Errorf("%s: got %d", path, got)
		}
	}
	if do("POST", "/api/program/start", `{"id":"intervals"}`, json).Code != 400 { // no treadmill
		t.Error("a program started without a treadmill")
	}
	if do("GET", "/api/hotkeys", "", nil).Code != 200 {
		t.Error("hotkeys endpoint")
	}

	// Trigger links need their key, and obey viewer control like a viewer.
	key := store.Get().TriggerKey
	if len(key) != 32 || strings.Contains(backup, key) {
		t.Fatalf("trigger key %q missing, or it leaked into the backup", key)
	}
	for path, want := range map[string]int{
		"/api/trigger/speed-up":                   403,
		"/api/trigger/speed-up?key=wrong":         403,
		"/api/trigger/nope?key=" + key:            400,
		"/api/trigger/speed-up?user=A&key=" + key: 400, // no treadmill connected
	} {
		if got := do("GET", path, "", nil).Code; got != want {
			t.Errorf("%s: got %d, want %d", path, got, want)
		}
	}
	if w := do("GET", "/api/trigger/speed-up?key="+key, "", map[string]string{"Origin": "https://evil.example"}); w.Code != 403 {
		t.Errorf("trigger link from a foreign page: %d", w.Code)
	}
	if do("POST", "/api/trigger-key", `{}`, json).Code != 200 || store.Get().TriggerKey == key {
		t.Error("the trigger key was not replaced")
	}
	if do("GET", "/api/trigger/speed-up?key="+key, "", nil).Code != 403 {
		t.Error("the old trigger key still works")
	}

	rec := do("GET", "/api/history/records", "", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"longestM":{"value":5000,"id":42`) {
		t.Errorf("records: %d %s", rec.Code, rec.Body)
	}
	if do("POST", "/api/program/cooldown", `{}`, json).Code != 400 { // no treadmill
		t.Error("a cool-down started without a treadmill")
	}
	cfg = do("GET", "/api/config", "", nil).Body.String()
	for _, bad := range []string{
		strings.Replace(cfg, `"sportType":"Walk"`, `"sportType":"Swim"`, 1),
		strings.Replace(cfg, `"cooldown":{"durationSec":180`, `"cooldown":{"durationSec":5`, 1),
	} {
		if bad == cfg || do("PUT", "/api/config", bad, json).Code != 400 {
			t.Errorf("an invalid setting was accepted: %.80s", bad)
		}
	}
	auto := strings.Replace(cfg, `"autoUpload":false`, `"autoUpload":true`, 1)
	if do("PUT", "/api/config", auto, json).Code != 200 || !store.Get().Strava.AutoUpload || time.Since(store.Get().Strava.AutoSince) > time.Minute {
		t.Error("automatic uploads were not turned on from now")
	}
	// Strava: nothing to sign in with yet, then a sign-in link, and a
	// callback that does not belong to it is turned away.
	if do("POST", "/api/strava/login", `{}`, json).Code != 400 {
		t.Error("Strava sign-in began without an application")
	}
	login := do("POST", "/api/strava/login", `{"clientId":"123","clientSecret":"str4va"}`, json)
	if login.Code != 200 || !strings.Contains(login.Body.String(), "redirect_uri=http%3A%2F%2Flocalhost%3A47821%2Fapi%2Fstrava%2Fcallback") || !strings.Contains(login.Body.String(), "scope=activity%3Awrite") {
		t.Errorf("Strava sign-in link: %d %s", login.Code, login.Body)
	}
	if w := do("GET", "/api/strava/callback?code=c&state=forged&scope=activity:write", "", nil); !strings.Contains(w.Body.String(), "sign-in failed") {
		t.Errorf("forged Strava callback: %s", w.Body)
	}
	if do("POST", "/api/history/42/strava", `{}`, json).Code != 400 || do("POST", "/api/strava/logout", `{}`, json).Code != 200 {
		t.Error("Strava upload without a sign-in, or sign-out")
	}

	// Credentials never leave through the config endpoint.
	_ = store.Update(func(c *config.Config) {
		c.Kick.ClientSecret, c.Twitch.AccessToken = "s3cret", "t0ken"
		c.Strava.ClientSecret, c.Strava.RefreshToken = "str4va", "str4va-refresh"
	})
	body := do("GET", "/api/config", "", nil).Body.String()
	if strings.Contains(body, "s3cret") || strings.Contains(body, "t0ken") || strings.Contains(body, "str4va") {
		t.Fatal("config endpoint leaked a credential")
	}
	if w := do("GET", "/api/state", "", nil); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "t0ken") {
		t.Fatal("state endpoint leaked a credential")
	}
}
