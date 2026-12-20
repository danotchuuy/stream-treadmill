package server

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/core"
)

func TestMCP(t *testing.T) {
	store, err := config.Open(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Port: 47821, App: core.New(store, "http://localhost:47821/api")}
	h := s.Handler()
	post := func(path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://127.0.0.1:47821"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	// call runs a tool and returns its text and whether it failed.
	call := func(tool, args string) (string, bool) {
		t.Helper()
		w := post("/mcp", `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"`+tool+`","arguments":`+args+`}}`)
		var res struct {
			Result struct {
				Content []struct{ Text string }
				IsError bool
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || len(res.Result.Content) != 1 {
			t.Fatalf("%s: unexpected reply %d %s", tool, w.Code, w.Body)
		}
		return res.Result.Content[0].Text, res.Result.IsError
	}

	w := post("/mcp", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{}}}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"protocolVersion":"2025-03-26"`) {
		t.Fatalf("initialize: %d %s", w.Code, w.Body)
	}
	if w := post("/mcp", `{"jsonrpc":"2.0","method":"notifications/initialized"}`); w.Code != 202 {
		t.Fatalf("notification: %d", w.Code)
	}
	if w := post("/mcp", `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`); !strings.Contains(w.Body.String(), "update_settings") {
		t.Fatalf("tools/list: %s", w.Body)
	}
	r := httptest.NewRequest("POST", "http://127.0.0.1:47821/mcp", strings.NewReader(`{}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != 403 {
		t.Fatalf("a foreign website reached the endpoint: %d", rec.Code)
	}

	// Off by default: the guide is readable, nothing else.
	if text, bad := call("get_guide", `{}`); bad || !strings.Contains(text, "Safety systems") || !strings.Contains(text, "currently: OFF") {
		t.Fatalf("guide while off: %v %.200s", bad, text)
	}
	for _, tool := range []string{"get_status", "get_settings", "update_settings"} {
		if text, bad := call(tool, `{"changes":{"units":"metric"}}`); !bad || !strings.Contains(text, "turned off") {
			t.Fatalf("%s worked while access is off: %s", tool, text)
		}
	}
	if store.Get().Units == "metric" {
		t.Fatal("settings changed while access is off")
	}

	if w := post("/api/mcp", `{"enabled":true}`); w.Code != 200 {
		t.Fatalf("enable: %d %s", w.Code, w.Body)
	}
	if text, bad := call("get_settings", `{}`); bad || !strings.Contains(text, `"limitsCanBeChanged": false`) || strings.Contains(text, "triggerKey") {
		t.Fatalf("get_settings: %v %s", bad, text)
	}
	if text, bad := call("get_status", `{}`); bad || !strings.Contains(text, "viewerControl") {
		t.Fatalf("get_status: %v %s", bad, text)
	}

	// A partial change merges; the activity log and revision note it.
	text, bad := call("update_settings", `{"changes":{"overlay":{"showPace":true},"overlayHidden":true}}`)
	if bad || !strings.Contains(text, `"overlay"`) {
		t.Fatalf("update: %v %s", bad, text)
	}
	c := store.Get()
	if !c.Overlay.ShowPace || !c.OverlayHidden || c.Overlay.Layout != "row" {
		t.Fatalf("overlay after update: %+v hidden=%v", c.Overlay, c.OverlayHidden)
	}
	st := s.App.Snapshot()
	if st.ConfigRev != 1 || len(st.Log) != 1 || st.Log[0].Platform != "assistant" || st.Log[0].Message != "changed overlay, overlayHidden" {
		t.Fatalf("change not recorded: rev=%d log=%+v", st.ConfigRev, st.Log)
	}

	// Limits are locked, misspellings and invalid values refused, all without saving.
	before := store.Get()
	for name, changes := range map[string]string{
		"limits":      `{"limits":{"maxSpeedKmh":20},"units":"metric"}`,
		"misspelling": `{"overlay":{"showPase":true}}`,
		"invalid":     `{"overlay":{"layout":"diagonal"}}`,
		"secrets":     `{"triggerKey":"x"}`,
		"access":      `{"mcp":{"allowLimits":true}}`,
		"empty":       `{}`,
	} {
		if text, bad := call("update_settings", `{"changes":`+changes+`}`); !bad {
			t.Fatalf("%s accepted: %s", name, text)
		}
	}
	if after := store.Get(); after.Limits != before.Limits || after.Units != before.Units || after.MCP.AllowLimits {
		t.Fatal("a refused change was saved")
	}

	// Reward links survive an assistant rewriting the action list.
	if err := store.Update(func(c *config.Config) { c.Actions[0].TwitchRewardID = "tw-1" }); err != nil {
		t.Fatal(err)
	}
	acts := store.Get().Actions
	acts[0].TwitchRewardID, acts[0].KickRewardID, acts[0].Cost = "", "stolen", 777
	b, _ := json.Marshal(map[string]any{"changes": map[string]any{"actions": acts}})
	if text, bad := call("update_settings", string(b)); bad {
		t.Fatalf("actions: %s", text)
	}
	if a := store.Get().Actions[0]; a.TwitchRewardID != "tw-1" || a.KickRewardID != "" || a.Cost != 777 {
		t.Fatalf("action after rewrite: %+v", a)
	}

	// Unlocked by the user, limits can change but stay validated.
	post("/api/mcp", `{"enabled":true,"allowLimits":true}`)
	if text, bad := call("update_settings", `{"changes":{"limits":{"maxSpeedKmh":4}}}`); bad || store.Get().Limits.MaxSpeedKmh != 4 {
		t.Fatalf("unlocked limits: %v %s", bad, text)
	}
	if _, bad := call("update_settings", `{"changes":{"limits":{"maxSpeedKmh":99}}}`); !bad {
		t.Fatal("a limit above the hard ceiling was accepted")
	}

	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:47821/api/guide", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "UNLOCKED") {
		t.Fatalf("guide: %d", w.Code)
	}
}
