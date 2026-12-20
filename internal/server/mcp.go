package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/core"
	"github.com/danotchuuy/stream-treadmill/internal/diag"
	"github.com/danotchuuy/stream-treadmill/internal/hotkey"
)

// This file is the app's Model Context Protocol server: one endpoint, /mcp,
// that lets an AI assistant running on the same PC read the live state and
// change the settings. It is off until turned on in Settings, it has no
// tool that moves the belt, and it cannot change the safety limits unless
// that is allowed separately.

// aiSettings is what an assistant may read and change.
type aiSettings struct {
	Units       string            `json:"units"`
	Limits      config.Limits     `json:"limits"`
	Overlay     config.Overlay    `json:"overlay"`
	Actions     []config.Action   `json:"actions"`
	Profile     config.Profile    `json:"profile"`
	Chat        config.Chat       `json:"chat"`
	CloseToTray bool              `json:"closeToTray"`
	AppSound    bool              `json:"appSound"`
	Programs    []config.Program  `json:"programs"`
	Hotkeys     map[string]string `json:"hotkeys"`
	Cooldown    config.Cooldown   `json:"cooldown"`
	Strava      struct {
		AutoUpload bool   `json:"autoUpload"`
		SportType  string `json:"sportType"`
	} `json:"strava"`
	OverlayHidden bool `json:"overlayHidden"`
	TestMode      bool `json:"testMode"`
}

func (s *Server) aiSettings() aiSettings {
	p, c := s.publicConfig(), s.App.Store.Get()
	a := aiSettings{
		Units: p.Units, Limits: p.Limits, Overlay: p.Overlay, Actions: p.Actions, Profile: p.Profile,
		Chat: p.Chat, CloseToTray: p.CloseToTray, AppSound: p.AppSound, Programs: p.Programs,
		Hotkeys: p.Hotkeys, Cooldown: p.Cooldown, OverlayHidden: c.OverlayHidden, TestMode: c.TestMode,
	}
	a.Strava.AutoUpload, a.Strava.SportType = p.Strava.AutoUpload, p.Strava.SportType
	return a
}

// mergePatch applies a JSON merge patch (RFC 7386): objects merge key by
// key, null removes a key, anything else (lists included) replaces.
func mergePatch(dst, patch map[string]any) {
	for k, v := range patch {
		pv, isObj := v.(map[string]any)
		dv, dstObj := dst[k].(map[string]any)
		switch {
		case v == nil:
			delete(dst, k)
		case isObj && dstObj:
			mergePatch(dv, pv)
		default:
			dst[k] = v
		}
	}
}

// updateSettings applies an assistant's changes and returns the top-level
// settings that ended up different.
func (s *Server) updateSettings(changes map[string]any) ([]string, error) {
	if len(changes) == 0 {
		return nil, errors.New(`"changes" must be an object with at least one setting`)
	}
	cur := s.aiSettings()
	before, _ := json.Marshal(cur)
	var doc map[string]any
	_ = json.Unmarshal(before, &doc)
	mergePatch(doc, changes)
	merged, _ := json.Marshal(doc)
	var next aiSettings
	dec := json.NewDecoder(bytes.NewReader(merged))
	dec.DisallowUnknownFields() // a misspelt setting is an error, not a silent no-op
	if err := dec.Decode(&next); err != nil {
		return nil, fmt.Errorf("the changes do not fit the settings: %s", strings.TrimPrefix(err.Error(), "json: "))
	}
	mcp := s.App.Store.Get().MCP
	if next.Limits != cur.Limits && !mcp.AllowLimits {
		return nil, errors.New(`the safety limits ("limits") are locked: the user has not allowed an assistant to change them. They can allow it under Settings → AI assistant access, or change the limits themselves on the Settings tab`)
	}
	// The links to rewards on Twitch and Kick belong to the app.
	old := map[string]config.Action{}
	for _, a := range cur.Actions {
		old[a.ID] = a
	}
	for i := range next.Actions {
		a := &next.Actions[i]
		a.TwitchRewardID, a.KickRewardID = old[a.ID].TwitchRewardID, old[a.ID].KickRewardID
	}

	in := s.publicConfig()
	in.Units, in.Limits, in.Overlay, in.Actions, in.Profile = next.Units, next.Limits, next.Overlay, next.Actions, next.Profile
	in.Chat, in.CloseToTray, in.AppSound, in.Programs = next.Chat, next.CloseToTray, next.AppSound, next.Programs
	in.Hotkeys, in.Cooldown = next.Hotkeys, next.Cooldown
	in.Strava.AutoUpload, in.Strava.SportType = next.Strava.AutoUpload, next.Strava.SportType
	if err := s.saveSettings(in); err != nil {
		return nil, err
	}
	if err := s.App.SetOverlayHidden(next.OverlayHidden); err != nil {
		return nil, err
	}
	if err := s.App.SetTestMode(next.TestMode); err != nil {
		return nil, err
	}

	after, _ := json.Marshal(s.aiSettings())
	var was, now map[string]json.RawMessage
	_ = json.Unmarshal(before, &was)
	_ = json.Unmarshal(after, &now)
	var changed []string
	for k := range now {
		if !bytes.Equal(was[k], now[k]) {
			changed = append(changed, k)
		}
	}
	sort.Strings(changed)
	if len(changed) > 0 {
		s.App.SettingsChanged("assistant", "changed "+strings.Join(changed, ", "))
	}
	return changed, nil
}

// aiStatus is the live state an assistant gets to see.
func (s *Server) aiStatus() map[string]any {
	st := s.App.Snapshot()
	out := map[string]any{
		"treadmill": st.Treadmill.Status, "simulated": st.Treadmill.Simulated, "heartRateMonitor": st.HRM.Status,
		"speedKmh": st.SpeedKmh, "inclinePct": st.InclinePct, "paused": st.Paused,
		"sessionDistanceM": st.DistanceM, "totalDistanceM": st.TotalDistanceM, "movingSec": st.MovingSec,
		"caloriesKcal": st.CaloriesKcal, "heartRate": st.HeartRate, "heartRateGuardActive": st.HRGuard,
		"viewerControl": st.ViewerControl, "testMode": st.TestMode, "overlayHidden": st.OverlayHidden,
		"displayUnits": st.Units, "twitch": st.Twitch.State, "kick": st.Kick.State,
		"appVersion": diag.Version,
	}
	if st.Program != nil {
		out["program"] = st.Program.Name
	}
	return out
}

// Guide is the plain-language description of what an assistant can do
// here and of the safety systems. It is served at GET /api/guide and as the
// get_guide tool.
func (s *Server) Guide() string {
	c := s.App.Store.Get()
	limits := "LOCKED. update_settings refuses any change to \"limits\". Only the user can unlock this (Settings → AI assistant access) or change the limits on the Settings tab."
	if c.MCP.AllowLimits {
		limits = "UNLOCKED by the user. You may change \"limits\", but treat them as the user's safety decision: change them only when asked to, and say exactly what you changed."
	}
	access := "OFF. The tools below are refused until the user turns on Settings → AI assistant access."
	if c.MCP.Enabled {
		access = "ON."
	}
	return strings.NewReplacer("{BASE}", s.BaseURL(), "{LIMITS}", limits, "{ACCESS}", access,
		"{SOUNDS}", strings.Join(config.AlertSounds, ", "), "{HOTKEYS}", strings.Join(hotkey.Commands, ", "),
		"{CHAT}", strings.Join(core.ChatCommands(), " ")).Replace(guideText)
}

const guideText = `# Stream Treadmill: guide for AI assistants

Stream Treadmill lets Twitch and Kick viewers change the speed and incline of a real Bluetooth treadmill while
the streamer walks on it, and shows an overlay in OBS. A person is standing on the machine. This guide says what
an assistant can do through the app and which safety systems are in force.

Assistant access is currently: {ACCESS}

## How to connect

- MCP server (streamable HTTP, JSON responses): {BASE}/mcp
- This guide as plain text: GET {BASE}/api/guide
- Reachable only from the same PC (127.0.0.1). Nothing is exposed to the network.

## What you can do

| Tool | What it does |
| --- | --- |
| get_guide | Returns this guide. |
| get_status | Live readings: connection, speed, incline, distance, heart rate, viewer control, test mode. Read-only. |
| get_settings | The current settings, plus the allowed values for sounds, shortcuts and so on. Read-only. |
| update_settings | Changes settings. Takes {"changes": {...}}: a partial copy of the settings from get_settings. |

How update_settings works:
- Objects are merged key by key, so {"overlay": {"showPace": true}} changes one overlay option.
- Lists ("actions", "programs", each program's "steps") are replaced whole. To edit one action, send the full
  "actions" list from get_settings with that entry changed. Leaving an entry out deletes it.
- A misspelt or unknown setting is an error; nothing is saved unless the whole change is valid.
- The reply lists which settings changed. Every change is written to the Activity list on the Dashboard as
  "assistant", so the user sees it.

The settings:
- units: "imperial" or "metric". Display only. Every speed in the settings is in km/h and every distance in
  metres whatever this says (1 mph = 1.609 km/h).
- overlay: what the OBS overlay shows and how it looks (show* switches, layout "row" or "column", colours as
  "#rrggbb", scale, opacity, goal distance, alert sound and volume, custom CSS).
- overlayHidden: true fades the overlay off the stream; sounds keep playing.
- actions: what viewers can redeem. type is speed_delta, speed_set, incline_delta, incline_set or light; value in
  km/h or percent; durationSec above 0 undoes the change after that time; cooldownSec; cost in channel points;
  bitsMin, giftMin, onSub, raidMin, hypeLevel are extra Twitch triggers (0 or false = off); sound is "" (the
  overlay's alert sound), one of {SOUNDS}, or "file:<name>" for a sound file listed by get_settings. Each action
  needs a unique id; make up a new one for a new action. Reward links to Twitch and Kick are kept by the app.
- programs: timed workouts. steps have durationSec (5 s to 6 h), speedKmh, inclinePct; rounds 0 repeats until
  stopped; lockViewers refuses viewer actions while it runs.
- cooldown: the cool-down ramp (durationSec 30 to 1800, endSpeedKmh, stopAtEnd).
- profile: weightKg and maxHeartRate, used for the calorie estimate and heart rate zones.
- chat: Twitch chat commands ({CHAT}) and announcements.
- hotkeys: system-wide shortcuts, such as {"pause": "Ctrl+Alt+P"}. Commands: {HOTKEYS}.
- strava: autoUpload and sportType ("Walk" or "Run").
- testMode: true keeps what is walked out of lifetime totals, records and uploads. Switching it ends the
  current session and starts a new one.
- closeToTray, appSound: app behaviour.
- limits: the safety limits, see below.

## What you cannot do

- Move the treadmill. There is no tool to start, stop, pause or change the speed or incline of the belt, or to
  set off a viewer action. Only the person on the treadmill, their viewers (inside the rules below) and their
  own programs do that.
- Turn viewer control on or off, connect or disconnect devices, or sign in to or out of Twitch, Kick or Strava.
- Read or change sign-in tokens, client secrets or the trigger-link key. They are never sent to you.
- Turn this access on, or unlock the safety limits. Only the user can, in the app.

## Safety systems

These are enforced by the app itself and stay in force whatever the settings say:

1. Safety limits ("limits": minSpeedKmh, maxSpeedKmh, minInclinePct, maxInclinePct, cooldownSec,
   heartRateLimit). Every command to the treadmill, from a viewer, a program, a shortcut or the user's own
   buttons, is clamped to these limits and to the range the treadmill itself reports. For assistants the limits
   are currently: {LIMITS}
2. Viewers can never start a stopped belt and no viewer action stops it. Viewer actions run only while the belt
   is already moving, and speed changes are refused while it is paused, stopped or slowing down.
3. Viewer control is off every time the app starts and only the user turns it on. Turning it off cancels pending
   timed undos.
4. Cooldowns: a minimum gap between any two viewer actions (limits.cooldownSec) plus each action's own
   cooldownSec prevent pile-ups. Refused redemptions are refunded where the platform allows it.
5. Heart rate guard: with limits.heartRateLimit set, once the heart rate has been at or above it for five
   seconds, viewers cannot raise the speed or incline and timed effects that made it harder are undone early. It
   clears after twenty seconds at five beats under the limit.
6. The local API answers only on 127.0.0.1 and rejects requests from other websites (host and origin checks).
7. The treadmill's own safety key and physical controls always work alongside the app.

## How to behave

- Settings you change take effect at once, possibly mid-stream while someone is walking. Make the change that
  was asked for and report what changed.
- Action values, program steps and the cool-down are clamped to the limits when they run, so a value outside the
  limits will not do what it says; keep values inside the limits shown by get_settings.
- Making the workout harder (faster actions, steeper programs, shorter cooldowns) is the user's call. Do it only
  on their request.
- Call get_settings before update_settings so that lists you send back are complete.
`

// ---- the protocol ----

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

var mcpVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

type mcpTool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations"`
}

var noInput = map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}

var mcpTools = []mcpTool{
	{"get_guide", "Guide and safety systems",
		"Read this first. Describes Stream Treadmill, what an assistant can and cannot do here, how update_settings works, and the safety systems that protect the person on the treadmill.",
		noInput, map[string]any{"readOnlyHint": true}},
	{"get_status", "Live status",
		"Live readings from the app: treadmill connection, speed (km/h), incline, session distance (m), heart rate, whether viewer control, test mode and the heart rate guard are on. Read-only.",
		noInput, map[string]any{"readOnlyHint": true}},
	{"get_settings", "Current settings",
		"The current settings (overlay, viewer actions, programs, cool-down, profile, chat, shortcuts, safety limits and more) and the allowed values for sounds and shortcuts. Speeds are km/h whatever the display units. Read-only.",
		noInput, map[string]any{"readOnlyHint": true}},
	{"update_settings", "Change settings",
		"Change settings. \"changes\" is a partial copy of the settings from get_settings: objects merge key by key, lists (actions, programs) are replaced whole, so send complete lists. Takes effect at once, possibly while someone is walking on the treadmill. Cannot move the belt. The safety limits are refused unless the user has unlocked them. Returns which settings changed.",
		map[string]any{
			"type":     "object",
			"required": []string{"changes"},
			"properties": map[string]any{"changes": map[string]any{
				"type":        "object",
				"description": `Settings to change, shaped like get_settings' "settings", for example {"overlay": {"showPace": true}}.`,
			}},
		}, map[string]any{"readOnlyHint": false, "destructiveHint": true, "idempotentHint": true}},
}

func toolText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.MarshalIndent(v, "", " ")
	return string(b)
}

// callTool runs one tool. An error here is the tool's own failure, which
// the assistant gets to read and act on.
func (s *Server) callTool(name string, args json.RawMessage) (any, error) {
	if name == "get_guide" {
		return s.Guide(), nil
	}
	if !s.App.Store.Get().MCP.Enabled {
		return nil, errors.New("assistant access is turned off in Stream Treadmill. The user can turn it on under Settings → AI assistant access")
	}
	switch name {
	case "get_status":
		return s.aiStatus(), nil
	case "get_settings":
		c := s.App.Store.Get()
		return map[string]any{
			"settings": s.aiSettings(),
			"reference": map[string]any{
				"limitsCanBeChanged": c.MCP.AllowLimits,
				"alertSounds":        config.AlertSounds,
				"soundFiles":         s.sounds(),
				"hotkeyCommands":     hotkey.Commands,
				"actionTypes":        []string{config.SpeedDelta, config.SpeedSet, config.InclineDelta, config.InclineSet, config.LightSet},
				"note":               "Speeds are km/h and distances metres whatever \"units\" says. See get_guide.",
			},
		}, nil
	case "update_settings":
		var in struct {
			Changes map[string]any `json:"changes"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return nil, errors.New(`the arguments must be {"changes": {...}}`)
		}
		changed, err := s.updateSettings(in.Changes)
		if err != nil {
			return nil, err
		}
		if len(changed) == 0 {
			return "Nothing changed: the settings already had these values.", nil
		}
		// Only the parts that changed, as saved, so the reply stays short.
		all, _ := json.Marshal(s.aiSettings())
		var now map[string]json.RawMessage
		_ = json.Unmarshal(all, &now)
		saved := map[string]json.RawMessage{}
		for _, k := range changed {
			saved[k] = now[k]
		}
		return map[string]any{"changed": changed, "now": saved}, nil
	}
	return nil, fmt.Errorf("unknown tool %q", name)
}

func (s *Server) rpc(req rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		version := mcpVersions[0]
		if slices.Contains(mcpVersions, p.ProtocolVersion) {
			version = p.ProtocolVersion
		}
		return map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "stream-treadmill", "title": "Stream Treadmill", "version": diag.Version},
			"instructions":    "Settings for Stream Treadmill, an app that lets stream viewers control a real treadmill someone is walking on. Call get_guide first: it explains the tools and the safety systems. You can read status and change settings; you cannot move the belt.",
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": mcpTools}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcError{-32602, "invalid tool call"}
		}
		if !slices.ContainsFunc(mcpTools, func(t mcpTool) bool { return t.Name == p.Name }) {
			return nil, &rpcError{-32602, "unknown tool: " + p.Name}
		}
		out, err := s.callTool(p.Name, p.Arguments)
		if err != nil {
			diag.Printf("mcp: %s refused: %v", p.Name, err)
			return map[string]any{"content": []any{map[string]any{"type": "text", "text": err.Error()}}, "isError": true}, nil
		}
		return map[string]any{"content": []any{map[string]any{"type": "text", "text": toolText(out)}}}, nil
	case "resources/list":
		return map[string]any{"resources": []any{}}, nil
	case "prompts/list":
		return map[string]any{"prompts": []any{}}, nil
	}
	return nil, &rpcError{-32601, "method not found: " + req.Method}
}

// mcp serves the Model Context Protocol over plain HTTP: every POST carries
// one JSON-RPC message (or a batch) and gets its answer as JSON. There are
// no sessions and no server-initiated messages, so GET is not offered.
func (s *Server) mcp(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "this endpoint takes MCP messages by POST; a description is at /api/guide", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "request too large"}})
		return
	}
	var reqs []rpcRequest
	batch := bytes.HasPrefix(bytes.TrimSpace(body), []byte("["))
	if batch {
		err = json.Unmarshal(body, &reqs)
	} else {
		reqs = make([]rpcRequest, 1)
		err = json.Unmarshal(body, &reqs[0])
	}
	if err != nil || len(reqs) == 0 {
		writeJSON(w, http.StatusBadRequest, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "not a JSON-RPC message"}})
		return
	}
	var out []rpcResponse
	for _, req := range reqs {
		if len(req.ID) == 0 || req.Method == "" { // a notification or a response: nothing to answer
			continue
		}
		res := rpcResponse{JSONRPC: "2.0", ID: req.ID}
		res.Result, res.Error = s.rpc(req)
		out = append(out, res)
	}
	switch {
	case len(out) == 0:
		w.WriteHeader(http.StatusAccepted)
	case batch:
		writeJSON(w, http.StatusOK, out)
	default:
		writeJSON(w, http.StatusOK, out[0])
	}
}

// mcpRoutes are the control panel's side of this: the switch and the guide.
func (s *Server) mcpRoutes(handle func(string, handler)) {
	handle("GET /api/guide", func(w http.ResponseWriter, r *http.Request) error {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, err := io.WriteString(w, s.Guide())
		return err
	})
	handle("POST /api/mcp", func(w http.ResponseWriter, r *http.Request) error {
		var in config.MCP
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if err := s.App.Store.Update(func(c *config.Config) { c.MCP = in }); err != nil {
			return err
		}
		diag.Printf("mcp: assistant access enabled=%v, limits unlocked=%v", in.Enabled, in.AllowLimits)
		writeJSON(w, http.StatusOK, s.publicConfig())
		return nil
	})
}
