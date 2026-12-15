package server

import (
	"encoding/base64"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/core"
)

func TestSounds(t *testing.T) {
	store, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Port: 47821, App: core.New(store, "http://localhost:47821/api"), Assets: fstest.MapFS{}}
	h := s.Handler()
	do := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:47821"+path, strings.NewReader(body))
		if method != "GET" {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	data := base64.StdEncoding.EncodeToString([]byte("RIFF....WAVEfmt "))

	for _, name := range []string{"notes.txt", "evil.exe", "", "noext"} {
		if w := do("POST", "/api/sounds", `{"name":"`+name+`","data":"`+data+`"}`); w.Code != 400 {
			t.Errorf("upload %q: got %d, want 400", name, w.Code)
		}
	}
	if w := do("POST", "/api/sounds", `{"name":"a.wav","data":"not base64!"}`); w.Code != 400 {
		t.Errorf("bad data: got %d, want 400", w.Code)
	}

	// A path in the name is dropped and odd characters replaced.
	w := do("POST", "/api/sounds", `{"name":"..\\..\\Power Up!.WAV","data":"`+data+`"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"Power Up_.wav"`) {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	if got := s.sounds(); len(got) != 1 || got[0] != "Power Up_.wav" {
		t.Fatalf("sounds: %v", got)
	}
	if !strings.Contains(do("GET", "/api/config", "").Body.String(), `"sounds":["Power Up_.wav"]`) {
		t.Error("the config does not list the sound file")
	}
	w = do("GET", "/api/sounds/Power%20Up_.wav", "")
	if w.Code != 200 || w.Header().Get("Content-Type") != "audio/wav" || !strings.HasPrefix(w.Body.String(), "RIFF") {
		t.Errorf("fetch: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	for _, p := range []string{"/api/sounds/missing.wav", "/api/sounds/..%2Fconfig.json", "/api/sounds/config.json"} {
		if w := do("GET", p, ""); w.Code != 404 {
			t.Errorf("GET %s: got %d, want 404", p, w.Code)
		}
	}

	for v, want := range map[string]bool{
		"": true, "off": true, "powerup": true, "file:Power Up_.wav": true,
		"laser": false, "file:../config.json": false, "file:a.txt": false, "file:": false,
	} {
		if got := validSound(v); got != want {
			t.Errorf("validSound(%q) = %v, want %v", v, got, want)
		}
	}

	if w := do("POST", "/api/sounds/remove", `{"name":"../config.json"}`); w.Code != 400 {
		t.Errorf("remove outside the folder: got %d, want 400", w.Code)
	}
	if w := do("POST", "/api/sounds/remove", `{"name":"Power Up_.wav"}`); w.Code != 200 || len(s.sounds()) != 0 {
		t.Errorf("remove: %d, left %v", w.Code, s.sounds())
	}
}
