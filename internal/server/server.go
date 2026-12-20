// Package server exposes the local HTTP API, the live state stream, the
// control panel and the OBS overlay. It only ever listens on 127.0.0.1.
package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/autostart"
	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/core"
	"github.com/danotchuuy/stream-treadmill/internal/diag"
	"github.com/danotchuuy/stream-treadmill/internal/history"
	"github.com/danotchuuy/stream-treadmill/internal/hotkey"
	"github.com/danotchuuy/stream-treadmill/internal/update"
)

// wailsOrigins are the origins the desktop window's pages are served from.
var wailsOrigins = []string{"http://wails.localhost", "https://wails.localhost", "wails://wails"}

type Server struct {
	App  *core.App
	Port int
	// Assets is the built frontend (index.html, overlay.html, assets/).
	Assets fs.FS
	// Update is the self-updater; nil disables the update endpoints.
	Update *update.Manager
	// OnShow brings the desktop window to the front; nil when there is none.
	OnShow func()
	// Hotkeys registers the system-wide shortcuts; nil disables them.
	Hotkeys *hotkey.Manager
}

// ApplyHotkeys registers the configured hotkeys. Call it once at start-up;
// saving the settings calls it again.
func (s *Server) ApplyHotkeys() {
	if s.Hotkeys != nil {
		st := s.Hotkeys.Apply(s.App.Store.Get().Hotkeys)
		for cmd, e := range st.Errors {
			diag.Printf("hotkey: %s: %s", cmd, e)
		}
	}
}

func (s *Server) hosts() []string {
	return []string{fmt.Sprintf("127.0.0.1:%d", s.Port), fmt.Sprintf("localhost:%d", s.Port)}
}

// BaseURL is where the control panel and overlay are reachable.
func (s *Server) BaseURL() string { return "http://" + s.hosts()[0] }

// Listen binds the port. It is separate from Serve so start-up fails loudly
// when the port is taken.
func (s *Server) Listen() (net.Listener, error) {
	return net.Listen("tcp", s.hosts()[0])
}

// ListenRetry is Listen for a just-updated app: the previous build may take
// a few seconds to shut down and release the port.
func (s *Server) ListenRetry(wait time.Duration) (net.Listener, error) {
	deadline := time.Now().Add(wait)
	for {
		l, err := s.Listen()
		if err == nil || time.Now().After(deadline) {
			return l, err
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func (s *Server) Serve(l net.Listener) error {
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	return srv.Serve(l)
}

type handler func(w http.ResponseWriter, r *http.Request) error

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func readJSON(r *http.Request, v any) error {
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20)).Decode(v); err != nil {
		return errors.New("invalid request body")
	}
	return nil
}

// guard rejects requests that did not come from the app's own pages. The API
// can move a treadmill, so a random website open in the user's browser must
// not be able to call it (CSRF) or reach it through DNS rebinding.
func (s *Server) guard(next http.Handler) http.Handler {
	hosts := s.hosts()
	allowed := map[string]bool{}
	for _, h := range hosts {
		allowed["http://"+h] = true
	}
	for _, o := range wailsOrigins {
		allowed[o] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != hosts[0] && r.Host != hosts[1] {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		origin := r.Header.Get("Origin")
		if origin != "" {
			if !allowed[origin] {
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// Browsers cannot send a JSON content type cross-site without a
		// preflight, which covers clients that omit Origin.
		if r.Method != http.MethodGet && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			http.Error(w, "JSON required", http.StatusUnsupportedMediaType)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// publicConfig is the config with every credential removed.
type publicConfig struct {
	Units   string          `json:"units"`
	Limits  config.Limits   `json:"limits"`
	Overlay config.Overlay  `json:"overlay"`
	Actions []config.Action `json:"actions"`
	Profile config.Profile  `json:"profile"`
	Chat    config.Chat     `json:"chat"`
	// CloseToTray keeps the app in the notification area when the window closes.
	CloseToTray bool `json:"closeToTray"`
	// AppSound plays the alert sound in the app when a viewer action lands.
	AppSound bool              `json:"appSound"`
	Programs []config.Program  `json:"programs"`
	Hotkeys  map[string]string `json:"hotkeys"`
	// ChatCommands lists the commands the app answers; read-only.
	ChatCommands []string `json:"chatCommands"`
	Twitch       struct {
		ClientID string `json:"clientId"`
	} `json:"twitch"`
	Kick struct {
		ClientID    string `json:"clientId"`
		HasSecret   bool   `json:"hasSecret"`
		RedirectURI string `json:"redirectUri"`
	} `json:"kick"`
	Cooldown config.Cooldown `json:"cooldown"`
	Strava   struct {
		ClientID    string `json:"clientId"`
		HasSecret   bool   `json:"hasSecret"`
		RedirectURI string `json:"redirectUri"`
		// AutoUpload and SportType are settings; the rest is read-only.
		AutoUpload bool   `json:"autoUpload"`
		SportType  string `json:"sportType"`
	} `json:"strava"`
	// TriggerURL is the trigger link without the action: append an action's
	// ID and "?key=" + TriggerKey. Read-only.
	TriggerURL string `json:"triggerUrl"`
	TriggerKey string `json:"triggerKey"`
	// Sounds lists the sound files the user added; read-only.
	Sounds     []string `json:"sounds"`
	OverlayURL string   `json:"overlayUrl"`
	// MCP is the AI settings access; changed with POST /api/mcp only.
	MCP struct {
		Enabled     bool   `json:"enabled"`
		AllowLimits bool   `json:"allowLimits"`
		URL         string `json:"url"`
		GuideURL    string `json:"guideUrl"`
	} `json:"mcp"`
}

func (s *Server) publicConfig() publicConfig {
	c := s.App.Store.Get()
	p := publicConfig{
		Units: c.Units, Limits: c.Limits, Overlay: c.Overlay, Actions: c.Actions,
		Profile: c.Profile, Chat: c.Chat, CloseToTray: c.CloseToTray, ChatCommands: core.ChatCommands(),
		AppSound: c.AppSound, Programs: c.Programs, Hotkeys: c.Hotkeys, Cooldown: c.Cooldown,
		TriggerURL: s.BaseURL() + "/api/trigger/", TriggerKey: c.TriggerKey,
	}
	p.Strava.ClientID, p.Strava.HasSecret = c.Strava.ClientID, c.Strava.ClientSecret != ""
	p.Strava.RedirectURI = s.RedirectBase() + "/strava/callback"
	p.Strava.AutoUpload, p.Strava.SportType = c.Strava.AutoUpload, c.Strava.SportType
	if p.Programs == nil {
		p.Programs = []config.Program{}
	}
	if p.Hotkeys == nil {
		p.Hotkeys = map[string]string{}
	}
	if p.Actions == nil {
		p.Actions = []config.Action{}
	}
	p.Twitch.ClientID = c.Twitch.ClientID
	p.Kick.ClientID = c.Kick.ClientID
	p.Kick.HasSecret = c.Kick.ClientSecret != ""
	p.Kick.RedirectURI = s.KickRedirectURI()
	p.OverlayURL = s.BaseURL() + "/overlay"
	p.Sounds = s.sounds()
	p.MCP.Enabled, p.MCP.AllowLimits = c.MCP.Enabled, c.MCP.AllowLimits
	p.MCP.URL, p.MCP.GuideURL = s.BaseURL()+"/mcp", s.BaseURL()+"/api/guide"
	return p
}

// saveSettings validates and stores the settings part of a publicConfig.
func (s *Server) saveSettings(in publicConfig) error {
	app := s.App
	next := config.Config{
		Units: in.Units, Limits: in.Limits, Overlay: in.Overlay, Actions: in.Actions,
		Profile: in.Profile, Chat: in.Chat, CloseToTray: in.CloseToTray,
		AppSound: in.AppSound, Programs: in.Programs, Hotkeys: in.Hotkeys, Cooldown: in.Cooldown,
		Strava: config.Strava{AutoUpload: in.Strava.AutoUpload, SportType: in.Strava.SportType},
	}
	// Pages loaded by a build without these settings leave them out.
	def := config.Default()
	if next.Cooldown == (config.Cooldown{}) {
		next.Cooldown = app.Store.Get().Cooldown
	}
	if next.Strava.SportType == "" {
		next.Strava.SportType = def.Strava.SportType
	}
	if err := validate(&next); err != nil {
		return err
	}
	if err := app.Store.Update(func(c *config.Config) { copySettings(c, &next) }); err != nil {
		return err
	}
	s.ApplyHotkeys()
	app.Notify()
	return nil
}

// RedirectBase is where the platforms' sign-in callbacks are served.
func (s *Server) RedirectBase() string {
	return fmt.Sprintf("http://localhost:%d/api", s.Port)
}

// KickRedirectURI is the callback to register in the Kick developer app.
func (s *Server) KickRedirectURI() string { return s.RedirectBase() + "/kick/callback" }

// ensureTriggerKey creates the secret for trigger links, or replaces it.
func (s *Server) ensureTriggerKey(replace bool) error {
	if !replace && s.App.Store.Get().TriggerKey != "" {
		return nil
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	return s.App.Store.Update(func(c *config.Config) { c.TriggerKey = hex.EncodeToString(b) })
}

func validate(c *config.Config) error {
	if c.Units != "imperial" && c.Units != "metric" {
		return errors.New("units must be imperial or metric")
	}
	l := c.Limits
	if l.MinSpeedKmh < 0 || l.MaxSpeedKmh > 25 || l.MinSpeedKmh > l.MaxSpeedKmh {
		return errors.New("speed limits must satisfy 0 ≤ min ≤ max ≤ 25 km/h")
	}
	if l.MinInclinePct < -10 || l.MaxInclinePct > 40 || l.MinInclinePct > l.MaxInclinePct {
		return errors.New("incline limits must satisfy -10 ≤ min ≤ max ≤ 40 %")
	}
	if l.CooldownSec < 0 {
		return errors.New("cooldown cannot be negative")
	}
	if l.HeartRateLimit != 0 && (l.HeartRateLimit < 60 || l.HeartRateLimit > 230) {
		return errors.New("the heart rate limit must be between 60 and 230 bpm, or 0 to turn it off")
	}
	if p := c.Profile; p.WeightKg < 20 || p.WeightKg > 300 || p.MaxHeartRate < 100 || p.MaxHeartRate > 230 {
		return errors.New("weight must be 20 to 300 kg (44 to 660 lb) and maximum heart rate 100 to 230 bpm")
	}
	if err := validateOverlay(&c.Overlay); err != nil {
		return err
	}
	ids := map[string]bool{}
	for _, a := range c.Actions {
		if a.ID == "" || ids[a.ID] {
			return errors.New("every action needs a unique id")
		}
		ids[a.ID] = true
		if strings.TrimSpace(a.Name) == "" {
			return errors.New("every action needs a name")
		}
		switch a.Type {
		case config.SpeedDelta, config.SpeedSet, config.InclineDelta, config.InclineSet:
		case config.LightSet:
			if _, _, _, _, err := core.ParseLight(a.Light); err != nil {
				return fmt.Errorf("action %q: %v", a.Name, err)
			}
		default:
			return fmt.Errorf("action %q has an unknown type", a.Name)
		}
		if a.DurationSec < 0 || a.CooldownSec < 0 || a.Cost < 0 || a.BitsMin < 0 || a.GiftMin < 0 || a.RaidMin < 0 || a.HypeLevel < 0 {
			return fmt.Errorf("action %q has a negative duration, cooldown, cost or trigger amount", a.Name)
		}
		if !validSound(a.Sound) {
			return fmt.Errorf("action %q has an unknown sound", a.Name)
		}
	}
	ids = map[string]bool{}
	if len(c.Programs) > 50 {
		return errors.New("at most 50 programs")
	}
	for _, p := range c.Programs {
		if p.ID == "" || ids[p.ID] {
			return errors.New("every program needs a unique id")
		}
		ids[p.ID] = true
		if strings.TrimSpace(p.Name) == "" || len(p.Name) > 60 {
			return errors.New("every program needs a name of at most 60 characters")
		}
		if len(p.Steps) == 0 || len(p.Steps) > 60 || p.Rounds < 0 || p.Rounds > 999 {
			return fmt.Errorf("program %q needs 1 to 60 steps and 0 to 999 rounds", p.Name)
		}
		for _, st := range p.Steps {
			if st.DurationSec < 5 || st.DurationSec > 6*3600 || st.SpeedKmh < 0 || st.SpeedKmh > 25 || st.InclinePct < -10 || st.InclinePct > 40 {
				return fmt.Errorf("program %q has a step outside 5 seconds to 6 hours, 0 to 25 km/h or -10 to 40 %%", p.Name)
			}
		}
	}
	if cd := c.Cooldown; cd.DurationSec < 30 || cd.DurationSec > 1800 || cd.EndSpeedKmh < 0.5 || cd.EndSpeedKmh > 25 {
		return errors.New("the cool-down must last 30 seconds to 30 minutes and end at 0.5 to 25 km/h")
	}
	if !slices.Contains(config.StravaSports, c.Strava.SportType) {
		return errors.New("the Strava activity type must be Walk or Run")
	}
	for cmd, combo := range c.Hotkeys {
		if !slices.Contains(hotkey.Commands, cmd) {
			return fmt.Errorf("unknown hotkey command %q", cmd)
		}
		if combo == "" {
			continue
		}
		if _, _, err := hotkey.Parse(combo); err != nil {
			return fmt.Errorf("hotkey %q: %w", combo, err)
		}
	}
	return nil
}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func validateOverlay(o *config.Overlay) error {
	if o.Layout != "row" && o.Layout != "column" {
		return errors.New("overlay layout must be row or column")
	}
	for _, c := range []string{o.TextColor, o.LabelColor, o.BackgroundColor} {
		if !hexColor.MatchString(c) {
			return errors.New("overlay colours must look like #1a2b3c")
		}
	}
	// The font name goes into a CSS value, so keep it to a plain name list.
	if len(o.FontFamily) > 100 || strings.ContainsAny(o.FontFamily, ";{}<>\\()") {
		return errors.New("overlay font must be a plain font name")
	}
	switch {
	case o.Scale < 0.4 || o.Scale > 4:
		return errors.New("overlay size must be between 40% and 400%")
	case o.BackgroundOpacity < 0 || o.BackgroundOpacity > 1:
		return errors.New("overlay background opacity must be between 0 and 1")
	case o.CornerRadius < 0 || o.CornerRadius > 80, o.Gap < 0 || o.Gap > 80:
		return errors.New("overlay corner radius and spacing must be between 0 and 80")
	case len(o.CustomCSS) > 20000:
		return errors.New("overlay custom CSS is limited to 20,000 characters")
	case o.GoalDistanceM < 0 || o.GoalDistanceM > 1e6, len(o.GoalLabel) > 40:
		return errors.New("the goal must be between 0 and 1000 km, with a caption of at most 40 characters")
	case !slices.Contains(config.AlertSounds, o.AlertSound), o.AlertVolume < 0 || o.AlertVolume > 1:
		return errors.New("unknown alert sound, or a volume outside 0 to 1")
	}
	return nil
}

func (s *Server) Handler() http.Handler {
	app := s.App
	if err := s.ensureTriggerKey(false); err != nil {
		diag.Printf("trigger links: could not create the key: %v", err)
	}
	api := http.NewServeMux()
	handle := func(pattern string, h handler) {
		api.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if err := h(w, r); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			}
		})
	}
	ok := func(w http.ResponseWriter) error {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return nil
	}

	handle("GET /api/state", func(w http.ResponseWriter, r *http.Request) error {
		writeJSON(w, http.StatusOK, app.Snapshot())
		return nil
	})
	api.HandleFunc("GET /api/events", s.events)
	s.soundRoutes(handle)
	// Plain-text diagnostic log for troubleshooting. Read-only.
	// The pages cannot write to the log themselves; this lets them record
	// what the browser reports, such as the state of its audio output.
	handle("POST /api/diagnostics/note", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Text string `json:"text"`
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		text := strings.Join(strings.Fields(in.Text), " ")
		if len(text) > 600 {
			text = text[:600]
		}
		diag.Printf("page: %s", text)
		return ok(w)
	})
	api.HandleFunc("GET /api/diagnostics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, diag.Text())
	})
	handle("GET /api/config", func(w http.ResponseWriter, r *http.Request) error {
		writeJSON(w, http.StatusOK, s.publicConfig())
		return nil
	})
	// Saves units, limits, overlay options and the action list together.
	handle("PUT /api/config", func(w http.ResponseWriter, r *http.Request) error {
		var in publicConfig
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if err := s.saveSettings(in); err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, s.publicConfig())
		return nil
	})
	s.mcpRoutes(handle)

	handle("POST /api/viewer-control", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Enabled bool `json:"enabled"`
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		app.SetViewerControl(in.Enabled)
		return ok(w)
	})
	handle("POST /api/test-mode", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Enabled bool `json:"enabled"`
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if err := app.SetTestMode(in.Enabled); err != nil {
			return err
		}
		return ok(w)
	})
	handle("POST /api/overlay/hidden", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Hidden bool `json:"hidden"`
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if err := app.SetOverlayHidden(in.Hidden); err != nil {
			return err
		}
		return ok(w)
	})
	handle("POST /api/session/reset", func(w http.ResponseWriter, r *http.Request) error {
		app.ResetSession()
		return ok(w)
	})
	handle("POST /api/total/reset", func(w http.ResponseWriter, r *http.Request) error {
		app.ResetTotal()
		return ok(w)
	})

	// Past sessions. The one in progress is included once it is long enough.
	handle("GET /api/history", func(w http.ResponseWriter, r *http.Request) error {
		writeJSON(w, http.StatusOK, app.History.List())
		return nil
	})
	sessionID := func(r *http.Request) (history.Session, error) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		x, found := app.History.Get(id)
		if !found {
			return x, errors.New("session not found")
		}
		return x, nil
	}
	// A session's readings every quarter minute, for its chart.
	handle("GET /api/history/{id}/series", func(w http.ResponseWriter, r *http.Request) error {
		x, err := sessionID(r)
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, app.History.Series(x.ID))
		return nil
	})
	// A session as an activity file for Strava, Garmin Connect and the like.
	handle("GET /api/history/{id}/activity.tcx", func(w http.ResponseWriter, r *http.Request) error {
		x, err := sessionID(r)
		if err != nil {
			return err
		}
		name := "treadmill-" + x.Start.Local().Format("2006-01-02-1504") + ".tcx"
		w.Header().Set("Content-Type", "application/vnd.garmin.tcx+xml")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		w.Header().Set("Cache-Control", "no-store")
		return history.WriteTCX(w, x, app.History.Series(x.ID))
	})

	// Everything but the sign-ins, as one file, and back again.
	handle("GET /api/backup", func(w http.ResponseWriter, r *http.Request) error {
		name := "stream-treadmill-backup-" + time.Now().Format("2006-01-02") + ".json"
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		w.Header().Set("Cache-Control", "no-store")
		return json.NewEncoder(w).Encode(s.backup())
	})
	handle("POST /api/restore", func(w http.ResponseWriter, r *http.Request) error {
		var in backupFile
		if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<20)).Decode(&in); err != nil {
			return errors.New("that file is not a Stream Treadmill backup")
		}
		if err := s.restore(&in); err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, s.publicConfig())
		return nil
	})

	handle("POST /api/program/start", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			ID string `json:"id"`
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if err := app.StartProgram(in.ID); err != nil {
			return err
		}
		return ok(w)
	})
	handle("POST /api/program/stop", func(w http.ResponseWriter, r *http.Request) error {
		app.StopProgram()
		return ok(w)
	})
	handle("POST /api/program/cooldown", func(w http.ResponseWriter, r *http.Request) error {
		if err := app.StartCooldown(); err != nil {
			return err
		}
		return ok(w)
	})

	// Trigger links: other tools (Streamer.bot, Mix It Up, a Stream Deck
	// "open website" key) fetch one to run an action. A plain GET, so the
	// secret key in the link stands in for the checks other calls rely on.
	api.HandleFunc("GET /api/trigger/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		q := r.URL.Query()
		key := app.Store.Get().TriggerKey
		if key == "" || subtle.ConstantTimeCompare([]byte(q.Get("key")), []byte(key)) != 1 {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "wrong or missing key"})
			return
		}
		if err := app.LinkTrigger(r.PathValue("id"), q.Get("user")); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	handle("POST /api/trigger-key", func(w http.ResponseWriter, r *http.Request) error {
		if err := s.ensureTriggerKey(true); err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, s.publicConfig())
		return nil
	})

	handle("GET /api/history/records", func(w http.ResponseWriter, r *http.Request) error {
		writeJSON(w, http.StatusOK, app.History.Records(time.Now()))
		return nil
	})
	handle("POST /api/history/{id}/strava", func(w http.ResponseWriter, r *http.Request) error {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		activity, err := app.UploadSession(ctx, id)
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, map[string]int64{"stravaId": activity})
		return nil
	})
	handle("POST /api/strava/login", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			ClientID     string `json:"clientId"`
			ClientSecret string `json:"clientSecret"`
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		err := app.Store.Update(func(c *config.Config) {
			if v := strings.TrimSpace(in.ClientID); v != "" {
				c.Strava.ClientID = v
			}
			if v := strings.TrimSpace(in.ClientSecret); v != "" {
				c.Strava.ClientSecret = v
			}
		})
		if err != nil {
			return err
		}
		u, err := app.Strava.Login()
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, map[string]string{"url": u})
		return nil
	})
	handle("POST /api/strava/logout", func(w http.ResponseWriter, r *http.Request) error {
		app.Strava.Logout()
		return ok(w)
	})
	// The browser lands here after the user approves the app on Strava.
	api.HandleFunc("GET /api/strava/callback", func(w http.ResponseWriter, r *http.Request) {
		msg := "Strava is connected. You can close this tab and return to Stream Treadmill."
		q := r.URL.Query()
		if e := q.Get("error"); e != "" {
			app.Strava.Cancel()
			msg = "Strava sign-in was cancelled: " + e
		} else if err := app.Strava.Callback(q.Get("code"), q.Get("state"), q.Get("scope")); err != nil {
			msg = "Strava sign-in failed: " + err.Error()
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>Stream Treadmill</title><body style="font:16px system-ui;margin:3rem"><p>%s</p>`, html.EscapeString(msg))
	})

	handle("POST /api/program/skip", func(w http.ResponseWriter, r *http.Request) error {
		if err := app.SkipProgramStep(); err != nil {
			return err
		}
		return ok(w)
	})
	handle("GET /api/hotkeys", func(w http.ResponseWriter, r *http.Request) error {
		st := hotkey.Status{Commands: hotkey.Commands, Errors: map[string]string{}}
		if s.Hotkeys != nil {
			st = s.Hotkeys.Status()
		}
		writeJSON(w, http.StatusOK, st)
		return nil
	})
	handle("POST /api/devices/retry", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Enabled bool `json:"enabled"`
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if err := app.SetRetryOnDrop(in.Enabled); err != nil {
			return err
		}
		return ok(w)
	})
	handle("POST /api/history/delete", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			ID int64 `json:"id"`
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if err := app.History.Delete(in.ID); err != nil {
			return err
		}
		return ok(w)
	})
	// A spreadsheet of the history, opened in the system browser to download.
	handle("GET /api/history.csv", func(w http.ResponseWriter, r *http.Request) error {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="stream-treadmill-history.csv"`)
		w.Header().Set("Cache-Control", "no-store")
		return app.History.WriteCSV(w)
	})

	// Used by a second launch of the app to surface the one already running.
	handle("POST /api/window/show", func(w http.ResponseWriter, r *http.Request) error {
		if s.OnShow == nil {
			return errors.New("this copy of the app has no window")
		}
		s.OnShow()
		return ok(w)
	})
	handle("GET /api/autostart", func(w http.ResponseWriter, r *http.Request) error {
		writeJSON(w, http.StatusOK, autostart.Get())
		return nil
	})
	handle("POST /api/autostart", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Enabled bool `json:"enabled"`
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if err := autostart.Set(in.Enabled); err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, autostart.Get())
		return nil
	})

	type deviceReq struct {
		Kind    string  `json:"kind"`
		Address string  `json:"address"`
		Name    string  `json:"name"`
		Value   float64 `json:"value"`
		// Delta, when present, is a relative change and Value is ignored.
		Delta *float64 `json:"delta"`
	}
	handle("POST /api/devices/scan", func(w http.ResponseWriter, r *http.Request) error {
		var in deviceReq
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if err := app.Scan(in.Kind); err != nil {
			return err
		}
		return ok(w)
	})
	handle("POST /api/devices/connect", func(w http.ResponseWriter, r *http.Request) error {
		var in deviceReq
		if err := readJSON(r, &in); err != nil {
			return err
		}
		switch {
		case in.Kind == "simulator":
			app.ConnectTreadmill("", "Simulated treadmill")
		case in.Address == "":
			return errors.New("no device selected")
		case in.Kind == "treadmill":
			app.ConnectTreadmill(in.Address, in.Name)
		case in.Kind == "hrm":
			app.ConnectHRM(in.Address, in.Name)
		default:
			return errors.New("unknown device kind")
		}
		return ok(w)
	})
	handle("POST /api/devices/reconnect", func(w http.ResponseWriter, r *http.Request) error {
		var in deviceReq
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if err := app.Reconnect(in.Kind); err != nil {
			return err
		}
		return ok(w)
	})
	handle("POST /api/devices/forget", func(w http.ResponseWriter, r *http.Request) error {
		var in deviceReq
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if err := app.Forget(in.Kind); err != nil {
			return err
		}
		return ok(w)
	})
	handle("POST /api/devices/urevo", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Enabled bool `json:"enabled"`
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if err := app.SetUrevoMode(in.Enabled); err != nil {
			return err
		}
		return ok(w)
	})
	handle("POST /api/lights", func(w http.ResponseWriter, r *http.Request) error {
		var in config.Light
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if err := app.SetLight(in); err != nil {
			return err
		}
		return ok(w)
	})
	handle("POST /api/lights/{which}", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			On bool `json:"on"`
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		var err error
		switch r.PathValue("which") {
		case "strip":
			err = app.SetLightStrip(in.On)
		case "beep":
			err = app.SetBeep(in.On)
		default:
			err = errors.New("unknown switch")
		}
		if err != nil {
			return err
		}
		return ok(w)
	})
	handle("POST /api/devices/auto-reconnect", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Enabled bool `json:"enabled"`
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if err := app.SetAutoReconnect(in.Enabled); err != nil {
			return err
		}
		return ok(w)
	})
	handle("POST /api/devices/disconnect", func(w http.ResponseWriter, r *http.Request) error {
		var in deviceReq
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if in.Kind == "hrm" {
			app.DisconnectHRM()
		} else {
			app.DisconnectTreadmill()
		}
		return ok(w)
	})
	handle("POST /api/treadmill/speed", func(w http.ResponseWriter, r *http.Request) error {
		var in deviceReq
		if err := readJSON(r, &in); err != nil {
			return err
		}
		var err error
		if in.Delta != nil {
			err = app.NudgeSpeed(*in.Delta)
		} else {
			err = app.SetSpeed(in.Value)
		}
		if err != nil {
			return err
		}
		return ok(w)
	})
	handle("POST /api/treadmill/start", func(w http.ResponseWriter, r *http.Request) error {
		if err := app.StartBelt(); err != nil {
			return err
		}
		return ok(w)
	})
	handle("POST /api/treadmill/pause", func(w http.ResponseWriter, r *http.Request) error {
		if err := app.PauseBelt(); err != nil {
			return err
		}
		return ok(w)
	})
	handle("POST /api/treadmill/stop", func(w http.ResponseWriter, r *http.Request) error {
		if err := app.StopBelt(); err != nil {
			return err
		}
		return ok(w)
	})
	handle("POST /api/treadmill/incline", func(w http.ResponseWriter, r *http.Request) error {
		var in deviceReq
		if err := readJSON(r, &in); err != nil {
			return err
		}
		var err error
		if in.Delta != nil {
			err = app.NudgeIncline(*in.Delta)
		} else {
			err = app.SetIncline(in.Value)
		}
		if err != nil {
			return err
		}
		return ok(w)
	})

	handle("POST /api/actions/{id}/test", func(w http.ResponseWriter, r *http.Request) error {
		if err := app.TestAction(r.PathValue("id")); err != nil {
			return err
		}
		return ok(w)
	})
	handle("POST /api/actions/{id}/reward", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Platform string `json:"platform"`
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		if err := app.CreateReward(ctx, r.PathValue("id"), in.Platform); err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, s.publicConfig())
		return nil
	})

	if s.Update != nil {
		status := func(w http.ResponseWriter) error {
			writeJSON(w, http.StatusOK, s.Update.Status())
			return nil
		}
		handle("GET /api/update", func(w http.ResponseWriter, r *http.Request) error { return status(w) })
		handle("POST /api/update/check", func(w http.ResponseWriter, r *http.Request) error {
			_ = s.Update.Check(r.Context()) // a failure is reported in the status
			return status(w)
		})
		handle("POST /api/update/install", func(w http.ResponseWriter, r *http.Request) error {
			// Installing restarts the app and drops the treadmill link.
			if st := app.Snapshot(); st.ViewerControl {
				return errors.New("turn viewer control off before updating")
			}
			if err := s.Update.Install(); err != nil {
				return err
			}
			return status(w)
		})
	}

	handle("POST /api/twitch/login", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			ClientID string `json:"clientId"`
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if id := strings.TrimSpace(in.ClientID); id != "" {
			if err := app.Store.Update(func(c *config.Config) { c.Twitch.ClientID = id }); err != nil {
				return err
			}
		}
		st, err := app.Twitch.Login()
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, st)
		return nil
	})
	handle("POST /api/twitch/logout", func(w http.ResponseWriter, r *http.Request) error {
		app.Twitch.Logout()
		return ok(w)
	})
	handle("POST /api/kick/login", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			ClientID     string `json:"clientId"`
			ClientSecret string `json:"clientSecret"`
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		err := app.Store.Update(func(c *config.Config) {
			if v := strings.TrimSpace(in.ClientID); v != "" {
				c.Kick.ClientID = v
			}
			if v := strings.TrimSpace(in.ClientSecret); v != "" {
				c.Kick.ClientSecret = v
			}
		})
		if err != nil {
			return err
		}
		u, err := app.Kick.Login()
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, map[string]string{"url": u})
		return nil
	})
	handle("POST /api/kick/logout", func(w http.ResponseWriter, r *http.Request) error {
		app.Kick.Logout()
		return ok(w)
	})
	// The browser lands here after the user approves the app on Kick.
	api.HandleFunc("GET /api/kick/callback", func(w http.ResponseWriter, r *http.Request) {
		msg := "Kick is connected. You can close this tab and return to Stream Treadmill."
		q := r.URL.Query()
		if e := q.Get("error"); e != "" {
			msg = "Kick sign-in was cancelled: " + e
		} else if err := app.Kick.Callback(q.Get("code"), q.Get("state")); err != nil {
			msg = "Kick sign-in failed: " + err.Error()
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>Stream Treadmill</title><body style="font:16px system-ui;margin:3rem"><p>%s</p>`, html.EscapeString(msg))
	})

	root := http.NewServeMux()
	root.Handle("/api/", api)
	root.HandleFunc("/mcp", s.mcp)
	// Pages served by this server use same-origin API calls. The desktop
	// window serves its own bootstrap.json pointing back here.
	root.HandleFunc("/bootstrap.json", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"apiBase": ""})
	})
	if s.Assets != nil {
		files := http.FileServerFS(s.Assets)
		root.HandleFunc("/overlay", func(w http.ResponseWriter, r *http.Request) {
			http.ServeFileFS(w, r, s.Assets, "overlay.html")
		})
		root.Handle("/", files)
	}
	return s.guard(root)
}

// events streams State as server-sent events, at most about ten per second.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	ch, cancel := s.App.Subscribe()
	defer cancel()
	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()
	for {
		b, _ := json.Marshal(s.App.Snapshot())
		if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
			return
		}
		fl.Flush()
		time.Sleep(100 * time.Millisecond)
	wait:
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ch:
				break wait
			case <-keepalive.C:
				if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
					return
				}
				fl.Flush()
			}
		}
	}
}

// copySettings copies everything the settings pages edit from one config to
// another, leaving sign-ins, remembered devices and totals alone.
func copySettings(dst, src *config.Config) {
	dst.Units, dst.Limits, dst.Overlay, dst.Actions = src.Units, src.Limits, src.Overlay, src.Actions
	dst.Profile, dst.Chat, dst.CloseToTray = src.Profile, src.Chat, src.CloseToTray
	dst.AppSound, dst.Programs, dst.Hotkeys = src.AppSound, src.Programs, src.Hotkeys
	dst.Cooldown, dst.Strava.SportType = src.Cooldown, src.Strava.SportType
	// Automatic uploads cover sessions from the moment they are turned on.
	if src.Strava.AutoUpload && !dst.Strava.AutoUpload {
		dst.Strava.AutoSince = time.Now()
	}
	dst.Strava.AutoUpload = src.Strava.AutoUpload
}

// backupFile is the app's settings and history in one file. It deliberately
// holds no sign-in tokens or secrets.
type backupFile struct {
	App     string                     `json:"app"`
	Version int                        `json:"version"`
	Created time.Time                  `json:"created"`
	Config  config.Config              `json:"config"`
	History []history.Session          `json:"history"`
	Series  map[string][]history.Point `json:"series"`
}

const backupApp = "stream-treadmill"

func (s *Server) backup() backupFile {
	c := s.App.Store.Get()
	c.TotalDistanceM = s.App.Snapshot().TotalDistanceM
	// Application IDs are not secret; tokens and the Kick secret stay behind.
	c.Twitch = config.Twitch{ClientID: c.Twitch.ClientID}
	c.Kick = config.Kick{ClientID: c.Kick.ClientID}
	c.Strava = config.Strava{ClientID: c.Strava.ClientID, AutoUpload: c.Strava.AutoUpload, SportType: c.Strava.SportType}
	c.TriggerKey, c.TestMode, c.OverlayHidden, c.MCP = "", false, false, config.MCP{}
	b := backupFile{App: backupApp, Version: 1, Created: time.Now(), Config: c, History: s.App.History.List(), Series: map[string][]history.Point{}}
	for _, x := range b.History {
		if pts := s.App.History.Series(x.ID); len(pts) > 0 {
			b.Series[strconv.FormatInt(x.ID, 10)] = pts
		}
	}
	return b
}

// restore applies a backup: settings replace the current ones, sessions are
// added to the history (replacing any with the same start time), and the
// current sign-ins are kept.
func (s *Server) restore(b *backupFile) error {
	if b.App != backupApp || b.Version != 1 {
		return errors.New("that file is not a Stream Treadmill backup")
	}
	if b.Config.Overlay.AlertSound == "" { // backups from before sounds existed
		b.Config.Overlay.AlertSound = "off"
	}
	// Backups from before the cool-down and Strava existed.
	if b.Config.Cooldown == (config.Cooldown{}) {
		b.Config.Cooldown = config.Default().Cooldown
	}
	if b.Config.Strava.SportType == "" {
		b.Config.Strava.SportType = config.Default().Strava.SportType
	}
	if err := validate(&b.Config); err != nil {
		return fmt.Errorf("the backup's settings are not valid: %w", err)
	}
	if b.Config.TotalDistanceM < 0 {
		return errors.New("the backup's settings are not valid: negative total distance")
	}
	err := s.App.Store.Update(func(c *config.Config) {
		copySettings(c, &b.Config)
		c.Devices = b.Config.Devices
		if c.Twitch.ClientID == "" {
			c.Twitch.ClientID = b.Config.Twitch.ClientID
		}
		if c.Kick.ClientID == "" {
			c.Kick.ClientID = b.Config.Kick.ClientID
		}
		if c.Strava.ClientID == "" {
			c.Strava.ClientID = b.Config.Strava.ClientID
		}
	})
	if err != nil {
		return err
	}
	for _, x := range b.History {
		if x.ID == 0 || x.Start.IsZero() {
			continue
		}
		if err := s.App.History.Upsert(x); err != nil {
			return err
		}
		if err := s.App.History.SaveSeries(x.ID, b.Series[strconv.FormatInt(x.ID, 10)]); err != nil {
			return err
		}
	}
	s.App.RestoreTotal(b.Config.TotalDistanceM)
	s.ApplyHotkeys()
	s.App.Notify()
	return nil
}
