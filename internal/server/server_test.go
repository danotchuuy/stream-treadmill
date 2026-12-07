package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/core"
)

func TestGuardAndRoutes(t *testing.T) {
	store, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Port: 47821, App: core.New(store, ""), Assets: fstest.MapFS{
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

	// Credentials never leave through the config endpoint.
	_ = store.Update(func(c *config.Config) { c.Kick.ClientSecret, c.Twitch.AccessToken = "s3cret", "t0ken" })
	body := do("GET", "/api/config", "", nil).Body.String()
	if strings.Contains(body, "s3cret") || strings.Contains(body, "t0ken") {
		t.Fatal("config endpoint leaked a credential")
	}
	if w := do("GET", "/api/state", "", nil); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "t0ken") {
		t.Fatal("state endpoint leaked a credential")
	}
}
