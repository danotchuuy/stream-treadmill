// Package core holds the app's live state and wires devices, streaming
// platforms and the action engine together.
package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/diag"
	"github.com/danotchuuy/stream-treadmill/internal/ftms"
	"github.com/danotchuuy/stream-treadmill/internal/history"
	"github.com/danotchuuy/stream-treadmill/internal/kick"
	"github.com/danotchuuy/stream-treadmill/internal/strava"
	"github.com/danotchuuy/stream-treadmill/internal/treadmill"
	"github.com/danotchuuy/stream-treadmill/internal/twitch"
)

type DeviceState struct {
	Status string `json:"status"` // disconnected, connecting, connected
	Name   string `json:"name"`
	// Remembered is the name of the last device of this kind, offered for
	// one-press reconnecting; empty when there is none.
	Remembered string `json:"remembered"`
	Simulated  bool   `json:"simulated"`
	Error      string `json:"error"`
	// Retry is above zero while the app is reconnecting by itself after a
	// dropped connection: the number of the attempt under way or coming up.
	Retry int `json:"retry"`
}

type ScanState struct {
	Kind    string            `json:"kind"` // treadmill or hrm
	Running bool              `json:"running"`
	Error   string            `json:"error"`
	Devices []treadmill.Found `json:"devices"`
}

type LogEntry struct {
	Time     time.Time `json:"time"`
	Platform string    `json:"platform"`
	User     string    `json:"user"`
	Action   string    `json:"action"`
	OK       bool      `json:"ok"`
	Message  string    `json:"message"`
}

// State is the snapshot streamed to the control panel and the overlay.
type State struct {
	Treadmill  DeviceState `json:"treadmill"`
	HRM        DeviceState `json:"hrm"`
	SpeedKmh   float64     `json:"speedKmh"`
	InclinePct float64     `json:"inclinePct"`
	DistanceM  float64     `json:"distanceM"` // this session
	// TotalDistanceM is the lifetime total, kept across sessions.
	TotalDistanceM float64 `json:"totalDistanceM"`
	HeartRate      int     `json:"heartRate"`
	// HRZone is the training zone, 1 to 5, or 0 without a heart rate.
	HRZone int `json:"hrZone"`
	// HRGuard is true while the heart rate is over the configured limit and
	// viewers are barred from making the workout harder.
	HRGuard bool `json:"hrGuard"`
	// Session totals, reset together with the distance.
	CaloriesKcal float64 `json:"caloriesKcal"`
	ElevationM   float64 `json:"elevationM"` // climbed
	// Alerts are recent viewer actions, for the overlay to announce.
	Alerts []Alert `json:"alerts"`
	// MovingSec is time spent with the belt moving this session.
	MovingSec     float64 `json:"movingSec"`
	ViewerControl bool    `json:"viewerControl"`
	// Countdown is the seconds left before a started belt moves; 0: none.
	Countdown int `json:"countdown"`
	// TestMode: what is walked does not count towards totals and records.
	TestMode bool `json:"testMode"`
	// ConfigRev goes up when settings change outside the control panel,
	// which then loads them again.
	ConfigRev int `json:"configRev"`
	// OverlayHidden: the overlay page shows nothing for now.
	OverlayHidden bool `json:"overlayHidden"`
	// Paused is true after the operator paused the belt from the app, until
	// it is started or stopped again or the treadmill disconnects.
	Paused bool          `json:"paused"`
	Scan   ScanState     `json:"scan"`
	Twitch twitch.Status `json:"twitch"`
	Kick   kick.Status   `json:"kick"`
	Strava strava.Status `json:"strava"`
	// SessionID identifies the session in progress in the history; 0
	// before the first step.
	SessionID int64 `json:"sessionId"`
	// UrevoMode: treadmills are connected with UREVO's own protocol.
	UrevoMode bool `json:"urevoMode"`
	// Lights describes the treadmill's light strip and beeper.
	Lights LightState `json:"lights"`
	// AutoReconnect: connect to the remembered devices when the app starts.
	AutoReconnect bool `json:"autoReconnect"`
	// RetryOnDrop: reconnect by itself after a dropped connection.
	RetryOnDrop bool `json:"retryOnDrop"`
	// Program is the interval program in progress, if any.
	Program *ProgramStatus `json:"program"`
	// Leaders are the viewers with the most actions this session.
	Leaders []Leader   `json:"leaders"`
	Log     []LogEntry `json:"log"`
	// Actions says, per action ID, whether viewers can use it right now.
	Actions map[string]ActionStatus `json:"actions"`
	// Copied from config so the overlay needs only this one stream.
	Units   string         `json:"units"`
	Overlay config.Overlay `json:"overlay"`
}

type App struct {
	lightBack *lightRevert // guarded by mu
	Store     *config.Store
	History   *history.Store
	Twitch    *twitch.Client
	Kick      *kick.Client
	ble       *treadmill.BLE

	mu   sync.Mutex
	st   State
	subs map[chan struct{}]struct{}

	dev    treadmill.Device
	devGen int // bumped on every connect/disconnect so stale callbacks are ignored
	hrm    io.Closer
	hrmGen int

	halted      bool // the operator paused or stopped the belt from the app
	haltSettled bool // ...and it has come to rest since
	lastSample  time.Time
	lastDevDist *float64
	// Treadmills may split their data across packets, so once a machine has
	// reported its own distance or energy, packets without it add nothing.
	devDistSeen   bool
	lastDevEnergy *int
	devEnergySeen bool

	sess     sessionStats
	hrAbove  time.Time // when the heart rate first reached the limit
	hrBelow  time.Time // when it first dropped back under it
	alertSeq int64
	chatLast map[string]time.Time

	retries   map[string]*retry // by device kind, while reconnecting
	program   *programRun
	leaders   map[string]int
	hypeLevel int // highest level acted on in the current hype train

	// say posts an announcement in chat; tests replace it.
	say func(text string)

	Strava   *strava.Client
	uploadMu sync.Mutex // one Strava upload at a time

	engine  engine
	rewards rewardSync
}

// New builds the app. redirectBase is where the sign-in callbacks of Kick and
// Strava are served, such as "http://localhost:47821/api".
func New(store *config.Store, redirectBase string) *App {
	a := &App{Store: store, ble: treadmill.NewBLE(), subs: map[chan struct{}]struct{}{}, chatLast: map[string]time.Time{}}
	a.retries, a.leaders = map[string]*retry{}, map[string]int{}
	hist, err := history.Open(store.Dir())
	if err != nil {
		diag.Printf("history: %v", err)
	}
	a.History = hist
	a.st.Treadmill.Status, a.st.HRM.Status = "disconnected", "disconnected"
	a.st.Twitch.State, a.st.Kick.State = "disconnected", "disconnected"
	a.st.TotalDistanceM = store.Get().TotalDistanceM
	a.engine.init()
	a.Twitch = &twitch.Client{
		Store: store,
		Handle: func(id, title, user string) (bool, bool, string) {
			return a.Redeem("twitch", id, title, user)
		},
		OnEvent: a.onTwitchEvent,
		OnStatus: func(s twitch.Status) {
			// The sign-in code is deliberately left out of the log.
			diag.Printf("twitch: %s user=%q error=%q notice=%q", s.State, s.User, s.Error, s.Notice)
			a.update(func(st *State) { st.Twitch = s })
		},
	}
	a.Kick = &kick.Client{
		Store: store, RedirectURI: redirectBase + "/kick/callback",
		Handle: func(id, title, user string) (bool, bool, string) {
			return a.Redeem("kick", id, title, user)
		},
		OnStatus: func(s kick.Status) {
			diag.Printf("kick: %s user=%q error=%q", s.State, s.User, s.Error)
			a.update(func(st *State) { st.Kick = s })
		},
	}
	a.say = a.sayInChat
	a.Strava = &strava.Client{
		Store: store, RedirectURI: redirectBase + "/strava/callback",
		OnStatus: func(s strava.Status) {
			diag.Printf("strava: %s user=%q error=%q", s.State, s.User, s.Error)
			a.update(func(st *State) { st.Strava = s })
		},
	}
	a.st.Strava.State = "disconnected"
	return a
}

// Start reconnects to the streaming platforms using saved sign-ins.
func (a *App) Start() {
	a.Twitch.Start()
	a.Kick.Start()
	a.Strava.Start()
	go a.autoUpload()
	go a.rewardLoop()
	go a.totalLoop()
	go a.programLoop()
	if a.Store.Get().Devices.AutoReconnect {
		// Connecting only reads from the devices; nothing moves until the
		// operator or an armed viewer action says so.
		_ = a.Reconnect("treadmill")
		_ = a.Reconnect("hrm")
	}
}

// Close releases the Bluetooth devices.
func (a *App) Close() {
	a.mu.Lock()
	a.cancelRetryLocked("treadmill")
	a.cancelRetryLocked("hrm")
	a.mu.Unlock()
	a.saveTotal()
	a.saveSession()
	a.hideRewards()
	a.DisconnectTreadmill()
	a.DisconnectHRM()
}

// ---- state plumbing ----

func (a *App) notifyLocked() {
	for ch := range a.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (a *App) update(fn func(*State)) {
	a.mu.Lock()
	fn(&a.st)
	a.notifyLocked()
	a.mu.Unlock()
}

// SettingsChanged records a settings change made outside the control
// panel in the activity log and tells the panel to load the settings again.
func (a *App) SettingsChanged(by, what string) {
	a.update(func(st *State) {
		st.ConfigRev++
		a.logLocked(LogEntry{Platform: by, User: "", Action: "settings", OK: true, Message: what})
	})
}

// Notify tells subscribers that config-derived state changed.
func (a *App) Notify() { a.update(func(*State) {}) }

// Subscribe returns a channel that receives a tick whenever state changes.
func (a *App) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	a.mu.Lock()
	a.subs[ch] = struct{}{}
	a.mu.Unlock()
	return ch, func() {
		a.mu.Lock()
		delete(a.subs, ch)
		a.mu.Unlock()
	}
}

func (a *App) Snapshot() State {
	cfg := a.Store.Get()
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.st
	s.Log = append([]LogEntry{}, a.st.Log...)
	s.Alerts = append([]Alert{}, a.st.Alerts...)
	s.HRZone = heartRateZone(s.HeartRate, cfg.Profile.MaxHeartRate)
	s.Scan.Devices = append([]treadmill.Found{}, a.st.Scan.Devices...)
	s.Units, s.Overlay, s.TestMode = cfg.Units, cfg.Overlay, cfg.TestMode
	s.OverlayHidden = cfg.OverlayHidden
	s.Treadmill.Remembered, s.HRM.Remembered = cfg.Devices.Treadmill.Name, cfg.Devices.HRM.Name
	s.AutoReconnect, s.RetryOnDrop = cfg.Devices.AutoReconnect, !cfg.Devices.NoRetry
	s.UrevoMode = cfg.Devices.Urevo
	s.Lights = LightState{Effect: cfg.Light.Effect, Color: cfg.Light.Color}
	if l, ok := a.dev.(treadmill.Lights); ok {
		s.Lights.Available = true
		s.Lights.Strip, s.Lights.Beep, s.Lights.Known = l.Switches()
	}
	if !a.sess.start.IsZero() {
		s.SessionID = a.sess.start.UnixMilli()
	}
	s.Program = a.programStatusLocked()
	s.Leaders = a.leadersLocked()
	s.Actions = make(map[string]ActionStatus, len(cfg.Actions))
	for _, act := range cfg.Actions {
		s.Actions[act.ID] = a.actionStatusLocked(act, cfg.Limits)
	}
	return s
}

func (a *App) logLocked(e LogEntry) {
	diag.Printf("action: platform=%s user=%q action=%q ok=%v: %s", e.Platform, e.User, e.Action, e.OK, e.Message)
	e.Time = time.Now()
	a.st.Log = append([]LogEntry{e}, a.st.Log...)
	if len(a.st.Log) > 50 {
		a.st.Log = a.st.Log[:50]
	}
}

// ---- devices ----

func (a *App) onSample(gen int, s treadmill.Sample) {
	cfg := a.Store.Get()
	a.mu.Lock()
	defer a.mu.Unlock()
	if gen != a.devGen {
		return
	}
	now := time.Now()
	dt := now.Sub(a.lastSample).Seconds()
	if a.lastSample.IsZero() || dt > 5 {
		dt = 0 // do not count gaps in telemetry as walking
	}
	a.lastSample = now

	if s.Countdown != nil {
		a.st.Countdown = *s.Countdown
	}
	if s.SpeedKmh != nil {
		a.st.SpeedKmh = *s.SpeedKmh
		// A pause or stop ends when the belt, having come to rest, moves
		// again, including when it was restarted from the treadmill's console.
		if a.halted {
			if a.st.SpeedKmh < 0.5 {
				a.haltSettled = true
			} else if a.haltSettled {
				a.halted, a.st.Paused = false, false
			}
		}
	}
	if s.InclinePct != nil {
		a.st.InclinePct = *s.InclinePct
		a.engine.inclineSeen = true
	}
	moving := a.st.SpeedKmh > 0.1
	if moving {
		a.st.MovingSec += dt
	}

	var walked float64
	if s.DistanceM != nil {
		// Add the machine's own distance deltas; a drop means it was reset.
		if a.lastDevDist != nil && *s.DistanceM >= *a.lastDevDist {
			walked = *s.DistanceM - *a.lastDevDist
		}
		d := *s.DistanceM
		a.lastDevDist, a.devDistSeen = &d, true
	} else if !a.devDistSeen {
		walked = a.st.SpeedKmh / 3.6 * dt
	}
	a.st.DistanceM += walked
	a.st.ElevationM += walked * max(a.st.InclinePct, 0) / 100
	if !a.st.Treadmill.Simulated && !cfg.TestMode { // simulated and test walking do not count
		a.st.TotalDistanceM += walked
	}

	// Calories: the machine's own count when it keeps one, else an estimate.
	if s.EnergyKcal != nil && *s.EnergyKcal > 0 {
		a.devEnergySeen = true
	}
	if a.devEnergySeen && !cfg.Profile.EstimateCalories {
		if s.EnergyKcal != nil {
			if a.lastDevEnergy != nil && *s.EnergyKcal >= *a.lastDevEnergy {
				a.st.CaloriesKcal += float64(*s.EnergyKcal - *a.lastDevEnergy)
			}
			e := *s.EnergyKcal
			a.lastDevEnergy = &e
		}
	} else {
		a.st.CaloriesKcal += kcalPerSecond(a.st.SpeedKmh, a.st.InclinePct, cfg.Profile.WeightKg) * dt
	}

	// A dedicated heart rate monitor wins over the treadmill's hand grips.
	if s.HeartRate != nil && a.hrm == nil {
		a.setHeartRateLocked(*s.HeartRate, cfg.Limits.HeartRateLimit)
	}
	if moving && dt > 0 {
		a.sess.addLocked(now, dt, a.st.HeartRate, a.st.Treadmill.Simulated, cfg.TestMode)
		a.sess.recordLocked(now, &a.st)
		a.milestonesLocked(cfg)
	}
	a.notifyLocked()
}

// dropTreadmillLocked forgets the current treadmill and returns it for closing.
func (a *App) dropTreadmillLocked(errMsg string) treadmill.Device {
	dev := a.dev
	a.dev = nil
	a.devGen++
	a.lastSample, a.lastDevDist, a.devDistSeen = time.Time{}, nil, false
	a.lastDevEnergy, a.devEnergySeen = nil, false
	a.cancelRevertsLocked()
	a.cancelLightRevertLocked()
	a.engine.reset()
	a.endProgramLocked("ended: the treadmill disconnected")
	if dev != nil || errMsg != "" {
		diag.Printf("treadmill: disconnected %s", errMsg)
	}
	a.st.Treadmill = DeviceState{Status: "disconnected", Error: errMsg}
	a.st.SpeedKmh, a.st.InclinePct, a.st.Countdown = 0, 0, 0
	a.st.Paused, a.halted = false, false
	if a.hrm == nil {
		a.setHeartRateLocked(0, 0)
	}
	a.notifyLocked()
	return dev
}

// DisconnectTreadmill disconnects on the operator's say-so, which also stops
// any automatic reconnecting.
func (a *App) DisconnectTreadmill() {
	a.mu.Lock()
	a.cancelRetryLocked("treadmill")
	a.mu.Unlock()
	a.disconnectTreadmill()
}

func (a *App) disconnectTreadmill() {
	a.mu.Lock()
	dev := a.dropTreadmillLocked("")
	a.mu.Unlock()
	if dev != nil {
		_ = dev.Close()
	}
}

// ConnectTreadmill connects in the background; progress shows up in State.
// An empty address connects the simulator.
func (a *App) ConnectTreadmill(address, name string) { a.connectTreadmill(address, name, false, 0) }

// connectTreadmill: attempt is above zero when this is an automatic retry
// after a dropped connection.
func (a *App) connectTreadmill(address, name string, reconnect bool, attempt int) {
	a.disconnectTreadmill()
	a.mu.Lock()
	if attempt == 0 {
		a.cancelRetryLocked("treadmill")
	}
	a.devGen++
	gen := a.devGen
	diag.Printf("treadmill: connecting to %q %s (retry %d)", name, address, attempt)
	a.st.Treadmill = DeviceState{Status: "connecting", Name: name, Simulated: address == "", Retry: attempt}
	a.notifyLocked()
	a.mu.Unlock()

	go func() {
		h := treadmill.Handlers{
			OnSample: func(s treadmill.Sample) { a.onSample(gen, s) },
			OnClosed: func(err error) {
				a.mu.Lock()
				if gen == a.devGen {
					a.dropTreadmillLocked(err.Error())
					a.scheduleRetryLocked("treadmill", 1)
				}
				a.mu.Unlock()
			},
		}
		var dev treadmill.Device
		var err error
		if address == "" {
			dev = treadmill.NewSim(h)
		} else {
			if a.Store.Get().Devices.Urevo {
				dev, err = a.ble.ConnectUrevo(address, name, reconnect, h)
			} else {
				dev, err = a.ble.ConnectTreadmill(address, name, reconnect, h)
			}
			if err == nil {
				a.remember("treadmill", name, address)
			}
		}
		a.mu.Lock()
		if gen != a.devGen { // user moved on while we were connecting
			a.mu.Unlock()
			if dev != nil {
				_ = dev.Close()
			}
			return
		}
		if err != nil {
			diag.Printf("treadmill: connect failed: %v", err)
			a.st.Treadmill = DeviceState{Status: "disconnected", Error: err.Error()}
			if attempt > 0 {
				a.scheduleRetryLocked("treadmill", attempt+1)
			}
		} else {
			a.cancelRetryLocked("treadmill")
			a.dev = dev
			info := dev.Info()
			diag.Printf("treadmill: connected, speed range %+v, incline range %+v", info.Speed, info.Incline)
			a.st.Treadmill = DeviceState{Status: "connected", Name: info.Name, Simulated: info.Simulated}
		}
		a.notifyLocked()
		a.mu.Unlock()
	}()
}

// DisconnectHRM disconnects on the operator's say-so, which also stops any
// automatic reconnecting.
func (a *App) DisconnectHRM() {
	a.mu.Lock()
	a.cancelRetryLocked("hrm")
	a.mu.Unlock()
	a.disconnectHRM()
}

func (a *App) disconnectHRM() {
	a.mu.Lock()
	h := a.hrm
	a.hrm = nil
	a.hrmGen++
	a.st.HRM = DeviceState{Status: "disconnected"}
	a.setHeartRateLocked(0, 0)
	a.notifyLocked()
	a.mu.Unlock()
	if h != nil {
		_ = h.Close()
	}
}

func (a *App) ConnectHRM(address, name string) { a.connectHRM(address, name, false, 0) }

func (a *App) connectHRM(address, name string, reconnect bool, attempt int) {
	a.disconnectHRM()
	a.mu.Lock()
	if attempt == 0 {
		a.cancelRetryLocked("hrm")
	}
	a.hrmGen++
	gen := a.hrmGen
	diag.Printf("hrm: connecting to %q %s (retry %d)", name, address, attempt)
	a.st.HRM = DeviceState{Status: "connecting", Name: name, Retry: attempt}
	a.notifyLocked()
	a.mu.Unlock()

	go func() {
		h, err := a.ble.ConnectHeartRate(address, name, reconnect,
			func(bpm int) {
				limit := a.Store.Get().Limits.HeartRateLimit
				a.mu.Lock()
				if gen == a.hrmGen {
					a.setHeartRateLocked(bpm, limit)
					a.notifyLocked()
				}
				a.mu.Unlock()
			},
			func(err error) {
				a.mu.Lock()
				if gen == a.hrmGen {
					a.hrm = nil
					a.hrmGen++
					diag.Printf("hrm: disconnected %v", err)
					a.st.HRM = DeviceState{Status: "disconnected", Error: err.Error()}
					a.setHeartRateLocked(0, 0)
					a.scheduleRetryLocked("hrm", 1)
					a.notifyLocked()
				}
				a.mu.Unlock()
			})
		a.mu.Lock()
		if gen != a.hrmGen {
			a.mu.Unlock()
			if h != nil {
				_ = h.Close()
			}
			return
		}
		if err != nil {
			diag.Printf("hrm: connect failed: %v", err)
			a.st.HRM = DeviceState{Status: "disconnected", Error: err.Error()}
			if attempt > 0 {
				a.scheduleRetryLocked("hrm", attempt+1)
			}
		} else {
			diag.Printf("hrm: connected")
			a.cancelRetryLocked("hrm")
			a.remember("hrm", name, address)
			a.hrm = h
			a.st.HRM = DeviceState{Status: "connected", Name: name}
		}
		a.notifyLocked()
		a.mu.Unlock()
	}()
}

// remember records a device that just connected, for Reconnect.
func (a *App) remember(kind, name, address string) {
	_ = a.Store.Update(func(c *config.Config) {
		d := config.SavedDevice{Name: name, Address: address}
		if kind == "hrm" {
			c.Devices.HRM = d
		} else {
			c.Devices.Treadmill = d
		}
	})
}

// Reconnect connects to the remembered treadmill or heart rate monitor
// without a manual scan. Progress shows up in State like any other connect.
func (a *App) Reconnect(kind string) error {
	d := a.Store.Get().Devices
	switch {
	case kind == "treadmill" && d.Treadmill.Name != "":
		a.connectTreadmill(d.Treadmill.Address, d.Treadmill.Name, true, 0)
	case kind == "hrm" && d.HRM.Name != "":
		a.connectHRM(d.HRM.Address, d.HRM.Name, true, 0)
	default:
		return errors.New("there is no remembered device to reconnect to")
	}
	return nil
}

// Forget drops the remembered device of the given kind.
func (a *App) Forget(kind string) error {
	err := a.Store.Update(func(c *config.Config) {
		if kind == "hrm" {
			c.Devices.HRM = config.SavedDevice{}
		} else {
			c.Devices.Treadmill = config.SavedDevice{}
		}
	})
	a.update(func(*State) { a.cancelRetryLocked(kind) })
	return err
}

// SetRetryOnDrop chooses whether a dropped device is reconnected by itself.
func (a *App) SetRetryOnDrop(on bool) error {
	err := a.Store.Update(func(c *config.Config) { c.Devices.NoRetry = !on })
	a.update(func(*State) {
		if !on {
			a.cancelRetryLocked("treadmill")
			a.cancelRetryLocked("hrm")
		}
	})
	return err
}

// RestoreTotal sets the lifetime distance, when restoring a backup.
func (a *App) RestoreTotal(m float64) {
	a.update(func(st *State) { st.TotalDistanceM = m })
	a.saveTotal()
}

// SetUrevoMode chooses the protocol for the next treadmill connection.
func (a *App) SetUrevoMode(on bool) error {
	err := a.Store.Update(func(c *config.Config) { c.Devices.Urevo = on })
	a.Notify()
	return err
}

// SetAutoReconnect chooses whether remembered devices connect at start-up.
func (a *App) SetAutoReconnect(on bool) error {
	err := a.Store.Update(func(c *config.Config) { c.Devices.AutoReconnect = on })
	a.Notify()
	return err
}

// Scan looks for treadmills ("treadmill") or heart rate monitors ("hrm").
func (a *App) Scan(kind string) error {
	service := ftms.ServiceFitnessMachine
	if kind == "hrm" {
		service = ftms.ServiceHeartRate
	} else if kind != "treadmill" {
		return errors.New("unknown device kind")
	}
	a.mu.Lock()
	if a.st.Scan.Running {
		a.mu.Unlock()
		return errors.New("a scan is already running")
	}
	a.st.Scan = ScanState{Kind: kind, Running: true}
	a.notifyLocked()
	a.mu.Unlock()

	go func() {
		err := a.ble.Scan(service, 8*time.Second, func(f treadmill.Found) {
			a.update(func(st *State) {
				for i, d := range st.Scan.Devices {
					if d.Address == f.Address {
						st.Scan.Devices[i] = f
						return
					}
				}
				st.Scan.Devices = append(st.Scan.Devices, f)
			})
		})
		a.update(func(st *State) {
			st.Scan.Running = false
			if err != nil {
				st.Scan.Error = err.Error()
			}
		})
	}()
	return nil
}

// ResetSession files the current session in the history and starts a new
// one with distance, time, calories and climb at zero. The lifetime total is
// not affected.
func (a *App) ResetSession() {
	a.saveSession()
	a.update(func(st *State) {
		st.DistanceM, st.MovingSec, st.CaloriesKcal, st.ElevationM = 0, 0, 0, 0
		a.sess = sessionStats{}
		clear(a.leaders)
	})
	go a.autoUpload()
}

// SetTestMode turns test mode on or off. The session in progress is filed
// first and a new one started, so each session is wholly one or the other.
func (a *App) SetTestMode(on bool) error {
	if a.Store.Get().TestMode == on {
		return nil
	}
	a.ResetSession()
	if err := a.Store.Update(func(c *config.Config) { c.TestMode = on }); err != nil {
		return err
	}
	a.update(func(*State) {})
	return nil
}

// SetOverlayHidden hides the overlay on the stream or shows it again.
func (a *App) SetOverlayHidden(hidden bool) error {
	if a.Store.Get().OverlayHidden == hidden {
		return nil
	}
	if err := a.Store.Update(func(c *config.Config) { c.OverlayHidden = hidden }); err != nil {
		return err
	}
	a.update(func(*State) {})
	return nil
}

// ResetTotal zeroes the lifetime distance.
func (a *App) ResetTotal() {
	a.update(func(st *State) { st.TotalDistanceM = 0 })
	a.saveTotal()
}

// saveTotal writes the lifetime distance to disk if it has changed.
func (a *App) saveTotal() {
	a.mu.Lock()
	total := a.st.TotalDistanceM
	a.mu.Unlock()
	if total == a.Store.Get().TotalDistanceM {
		return
	}
	if err := a.Store.Update(func(c *config.Config) { c.TotalDistanceM = total }); err != nil {
		diag.Printf("total distance: could not save: %v", err)
	}
}

// totalLoop saves the lifetime distance every half minute, so a crash loses
// at most that much walking.
func (a *App) totalLoop() {
	for range time.Tick(30 * time.Second) {
		a.saveTotal()
		a.saveSession()
	}
}

// CreateReward creates the reward for an action on a platform and remembers
// its ID, so redemptions can be matched exactly and refunded on failure.
func (a *App) CreateReward(ctx context.Context, actionID, platform string) error {
	var act *config.Action
	for _, x := range a.Store.Get().Actions {
		if x.ID == actionID {
			act = &x
			break
		}
	}
	if act == nil {
		return errors.New("action not found; save your actions first")
	}
	var id string
	var err error
	switch platform {
	case "twitch":
		id, err = a.Twitch.CreateReward(ctx, act.Name, act.Cost, act.CooldownSec)
	case "kick":
		id, err = a.Kick.CreateReward(ctx, act.Name, act.Cost)
	default:
		return fmt.Errorf("unknown platform %q", platform)
	}
	if err != nil {
		return err
	}
	return a.Store.Update(func(cfg *config.Config) {
		for i := range cfg.Actions {
			if cfg.Actions[i].ID == actionID {
				if platform == "twitch" {
					cfg.Actions[i].TwitchRewardID = id
				} else {
					cfg.Actions[i].KickRewardID = id
				}
			}
		}
	})
}
