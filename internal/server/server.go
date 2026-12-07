// Package server exposes the local HTTP API, the live state stream, the
// control panel and the OBS overlay. It only ever listens on 127.0.0.1.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/autostart"
	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/core"
	"github.com/danotchuuy/stream-treadmill/internal/diag"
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
	OverlayURL string `json:"overlayUrl"`
}

func (s *Server) publicConfig() publicConfig {
	c := s.App.Store.Get()
	p := publicConfig{
		Units: c.Units, Limits: c.Limits, Overlay: c.Overlay, Actions: c.Actions,
		Profile: c.Profile, Chat: c.Chat, CloseToTray: c.CloseToTray, ChatCommands: core.ChatCommands(),
	}
	if p.Actions == nil {
		p.Actions = []config.Action{}
	}
	p.Twitch.ClientID = c.Twitch.ClientID
	p.Kick.ClientID = c.Kick.ClientID
	p.Kick.HasSecret = c.Kick.ClientSecret != ""
	p.Kick.RedirectURI = s.KickRedirectURI()
	p.OverlayURL = s.BaseURL() + "/overlay"
	return p
}

// KickRedirectURI is the callback to register in the Kick developer app.
func (s *Server) KickRedirectURI() string {
	return fmt.Sprintf("http://localhost:%d/api/kick/callback", s.Port)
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
		default:
			return fmt.Errorf("action %q has an unknown type", a.Name)
		}
		if a.DurationSec < 0 || a.CooldownSec < 0 || a.Cost < 0 || a.BitsMin < 0 || a.GiftMin < 0 {
			return fmt.Errorf("action %q has a negative duration, cooldown, cost or trigger amount", a.Name)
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
	}
	return nil
}

func (s *Server) Handler() http.Handler {
	app := s.App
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
	// Plain-text diagnostic log for troubleshooting. Read-only.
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
		next := config.Config{
			Units: in.Units, Limits: in.Limits, Overlay: in.Overlay, Actions: in.Actions,
			Profile: in.Profile, Chat: in.Chat, CloseToTray: in.CloseToTray,
		}
		if err := validate(&next); err != nil {
			return err
		}
		err := app.Store.Update(func(c *config.Config) {
			c.Units, c.Limits, c.Overlay, c.Actions = next.Units, next.Limits, next.Overlay, next.Actions
			c.Profile, c.Chat, c.CloseToTray = next.Profile, next.Chat, next.CloseToTray
		})
		if err != nil {
			return err
		}
		app.Notify()
		writeJSON(w, http.StatusOK, s.publicConfig())
		return nil
	})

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
