// Package config loads and saves the app's settings as a JSON file in the
// user's config directory (%APPDATA%\StreamTreadmill on Windows).
package config

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Action types.
const (
	SpeedDelta   = "speed_delta"
	SpeedSet     = "speed_set"
	InclineDelta = "incline_delta"
	InclineSet   = "incline_set"
	// LightSet changes the treadmill's light strip instead of the belt.
	LightSet = "light"
)

// Light is a setting of the treadmill's light strip: an effect number
// (see the urevo package) and, for the steady colour effect, "#rrggbb".
type Light struct {
	Effect int    `json:"effect"`
	Color  string `json:"color"`
}

// Action is something a viewer can redeem. Speeds are km/h, inclines percent.
type Action struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"` // also the reward title on Twitch/Kick
	Enabled bool    `json:"enabled"`
	Type    string  `json:"type"`
	Value   float64 `json:"value"`
	// DurationSec > 0 undoes the change after that many seconds.
	DurationSec int `json:"durationSec"`
	CooldownSec int `json:"cooldownSec"`
	Cost        int `json:"cost"`
	// Reward IDs are set when the app created the reward on the platform.
	TwitchRewardID string `json:"twitchRewardId"`
	KickRewardID   string `json:"kickRewardId"`
	// Twitch triggers besides the channel reward. Zero or false means off.
	// BitsMin: a cheer of at least this many bits. GiftMin: at least this
	// many gifted subs at once. OnSub: any new or renewed subscription.
	BitsMin int  `json:"bitsMin"`
	GiftMin int  `json:"giftMin"`
	OnSub   bool `json:"onSub"`
	// RaidMin: an incoming raid with at least this many viewers.
	// HypeLevel: a hype train reaching exactly this level.
	RaidMin   int `json:"raidMin"`
	HypeLevel int `json:"hypeLevel"`
	// Light is what a LightSet action sets the light strip to.
	Light Light `json:"light"`
	// Sound is what the overlay plays when the action runs: "" for the
	// overlay's own alert sound, one of AlertSounds, or "file:" and the
	// name of a sound file the user added.
	Sound string `json:"sound"`
}

// ProgramStep is one stretch of an interval program.
type ProgramStep struct {
	DurationSec int     `json:"durationSec"`
	SpeedKmh    float64 `json:"speedKmh"`
	InclinePct  float64 `json:"inclinePct"`
}

// Program is a timed workout: the app sets each step's speed (and incline)
// in turn. Like every command it stays inside the safety limits.
type Program struct {
	ID    string        `json:"id"`
	Name  string        `json:"name"`
	Steps []ProgramStep `json:"steps"`
	// Rounds is how many times the steps run; 0 repeats until stopped.
	Rounds int `json:"rounds"`
	// SetIncline also commands each step's incline. Off for treadmills
	// without a motorised incline.
	SetIncline bool `json:"setIncline"`
	// LockViewers hides and refuses viewer actions while the program runs.
	LockViewers bool `json:"lockViewers"`
}

// MCP is the AI settings access (see the server's /mcp endpoint).
type MCP struct {
	Enabled bool `json:"enabled"`
	// AllowLimits lets the assistant change the safety limits as well.
	AllowLimits bool `json:"allowLimits"`
}

// Limits bound everything the app will ever ask the treadmill to do.
type Limits struct {
	MinSpeedKmh   float64 `json:"minSpeedKmh"`
	MaxSpeedKmh   float64 `json:"maxSpeedKmh"`
	MinInclinePct float64 `json:"minInclinePct"`
	MaxInclinePct float64 `json:"maxInclinePct"`
	// CooldownSec is the minimum gap between any two viewer actions.
	CooldownSec int `json:"cooldownSec"`
	// HeartRateLimit, when above zero, stops viewers making the workout
	// harder while the heart rate stays at or above it.
	HeartRateLimit int `json:"heartRateLimit"`
}

// Profile describes the person on the treadmill.
type Profile struct {
	WeightKg float64 `json:"weightKg"`
	// MaxHeartRate sets the heart rate zones.
	MaxHeartRate int `json:"maxHeartRate"`
	// EstimateCalories ignores the treadmill's own calorie count and always
	// estimates from speed, incline and weight.
	EstimateCalories bool `json:"estimateCalories"`
}

// Chat configures the Twitch chat commands (!speed, !distance, ...).
type Chat struct {
	Enabled bool `json:"enabled"`
	// AnnounceActions posts in Twitch chat when a viewer changes the
	// treadmill; AnnounceMilestones when a mile or kilometre, the goal or a
	// new record is reached.
	AnnounceActions    bool `json:"announceActions"`
	AnnounceMilestones bool `json:"announceMilestones"`
}

// Cooldown configures the cool-down button: the speed (and incline) step
// down over DurationSec to EndSpeedKmh, then the belt stops.
type Cooldown struct {
	DurationSec int     `json:"durationSec"`
	EndSpeedKmh float64 `json:"endSpeedKmh"`
	// StopAtEnd stops the belt when the cool-down is over.
	StopAtEnd bool `json:"stopAtEnd"`
}

// Strava holds the sign-in for uploading sessions to Strava, through an API
// application the user registers themselves.
type Strava struct {
	ClientID     string    `json:"clientId"`
	ClientSecret string    `json:"clientSecret"`
	AccessToken  string    `json:"accessToken"`
	RefreshToken string    `json:"refreshToken"`
	Expiry       time.Time `json:"expiry"`
	Athlete      string    `json:"athlete"`
	// AutoUpload sends every finished session; only those that began
	// after AutoSince, when the option was turned on.
	AutoUpload bool      `json:"autoUpload"`
	AutoSince  time.Time `json:"autoSince"`
	// SportType is what Strava files the activity as: "Walk" or "Run".
	SportType string `json:"sportType"`
}

// StravaSports are the values Strava.SportType may take.
var StravaSports = []string{"Walk", "Run"}

type Overlay struct {
	ShowSpeed     bool `json:"showSpeed"`
	ShowDistance  bool `json:"showDistance"`
	ShowIncline   bool `json:"showIncline"`
	ShowHeartRate bool `json:"showHeartRate"`
	ShowTotal     bool `json:"showTotal"` // lifetime distance
	ShowTime      bool `json:"showTime"`  // moving time this session
	ShowCalories  bool `json:"showCalories"`
	ShowElevation bool `json:"showElevation"` // climb this session
	ShowPace      bool `json:"showPace"`
	// ShowAlerts announces viewer actions, with a countdown for timed ones.
	ShowAlerts bool `json:"showAlerts"`
	// HeartRateZones colours the heart rate by training zone.
	HeartRateZones bool `json:"heartRateZones"`
	// A session distance goal with a progress bar. Zero metres means none.
	ShowGoal      bool    `json:"showGoal"`
	GoalDistanceM float64 `json:"goalDistanceM"`
	GoalLabel     string  `json:"goalLabel"`
	// ShowProgram shows the running interval program and its countdown.
	ShowProgram bool `json:"showProgram"`
	// ShowLeaderboard lists the viewers with the most actions this session.
	ShowLeaderboard bool `json:"showLeaderboard"`
	// AlertSound plays when a viewer action is announced: "off" or the
	// name of a built-in sound. AlertVolume is 0..1.
	AlertSound  string  `json:"alertSound"`
	AlertVolume float64 `json:"alertVolume"`

	// Style. Colours are "#rrggbb".
	Layout            string  `json:"layout"` // "row" or "column"
	FontFamily        string  `json:"fontFamily"`
	Scale             float64 `json:"scale"` // 1 = default size
	TextColor         string  `json:"textColor"`
	LabelColor        string  `json:"labelColor"`
	BackgroundColor   string  `json:"backgroundColor"`
	BackgroundOpacity float64 `json:"backgroundOpacity"` // 0..1
	CornerRadius      int     `json:"cornerRadius"`      // px at scale 1
	Gap               int     `json:"gap"`               // px between tiles at scale 1
	ShowLabels        bool    `json:"showLabels"`
	// CustomCSS is appended to the overlay page for anything the controls
	// above do not cover.
	CustomCSS string `json:"customCss"`
}

// AlertSounds are the values Overlay.AlertSound may take.
var AlertSounds = []string{"off", "chime", "blip", "bell", "arcade", "powerup"}

// DefaultOverlay is the look the overlay ships with.
func DefaultOverlay() Overlay {
	return Overlay{
		ShowSpeed: true, ShowDistance: true, ShowIncline: true, ShowHeartRate: true,
		ShowAlerts: true, ShowGoal: true, GoalLabel: "Goal",
		ShowProgram: true, AlertSound: "off", AlertVolume: 0.6,
		Layout: "row", FontFamily: "Segoe UI", Scale: 1,
		TextColor: "#ffffff", LabelColor: "#a9b4c7",
		BackgroundColor: "#0e1016", BackgroundOpacity: 0.78,
		CornerRadius: 14, Gap: 12, ShowLabels: true,
	}
}

// SavedDevice identifies a Bluetooth device for reconnecting. The name
// matters as much as the address: phones change address every few minutes.
type SavedDevice struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

type Devices struct {
	Treadmill SavedDevice `json:"treadmill"`
	HRM       SavedDevice `json:"hrm"`
	// AutoReconnect connects to both when the app starts.
	AutoReconnect bool `json:"autoReconnect"`
	// NoRetry turns off reconnecting by itself after a dropped connection.
	NoRetry bool `json:"noRetry"`
	// Urevo connects to the treadmill with UREVO's own protocol instead of
	// FTMS, which adds control of its lights and beeper.
	Urevo bool `json:"urevo"`
}

type Twitch struct {
	ClientID     string `json:"clientId"`
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
	UserID       string `json:"userId"`
	Login        string `json:"login"`
}

type Kick struct {
	ClientID     string    `json:"clientId"`
	ClientSecret string    `json:"clientSecret"`
	AccessToken  string    `json:"accessToken"`
	RefreshToken string    `json:"refreshToken"`
	Expiry       time.Time `json:"expiry"`
	Username     string    `json:"username"`
}

type Config struct {
	Port    int      `json:"port"`
	Units   string   `json:"units"` // "imperial" or "metric"
	Limits  Limits   `json:"limits"`
	Overlay Overlay  `json:"overlay"`
	Actions []Action `json:"actions"`
	Twitch  Twitch   `json:"twitch"`
	Kick    Kick     `json:"kick"`
	// Devices remembers the last treadmill and heart rate monitor used.
	Devices Devices `json:"devices"`
	// TotalDistanceM is the lifetime distance walked on real treadmills.
	TotalDistanceM float64 `json:"totalDistanceM"`
	Profile        Profile `json:"profile"`
	Chat           Chat    `json:"chat"`
	// TestMode keeps what is walked out of the lifetime distance, records,
	// streaks and automatic uploads, for trying things on the real treadmill.
	TestMode bool `json:"testMode"`
	// MCP lets an AI assistant on this PC read and change the settings.
	MCP MCP `json:"mcp"`
	// OverlayHidden takes the overlay off the stream without touching the
	// OBS source; its sounds keep playing.
	OverlayHidden bool `json:"overlayHidden"`
	// CloseToTray keeps the app running in the notification area when its
	// window is closed.
	CloseToTray bool `json:"closeToTray"`
	// AppSound plays the alert sound in the app itself, for the person on
	// the treadmill, whenever a viewer action lands.
	AppSound bool      `json:"appSound"`
	Programs []Program `json:"programs"`
	// Hotkeys maps a command name (see package hotkey) to a system-wide
	// key combination such as "Ctrl+Alt+P". Missing or empty means none.
	Hotkeys  map[string]string `json:"hotkeys"`
	Cooldown Cooldown          `json:"cooldown"`
	Strava   Strava            `json:"strava"`
	// TriggerKey is the secret in the trigger links other tools call to
	// run an action. Created on first start.
	TriggerKey string `json:"triggerKey"`
	// Light is the light strip setting last chosen in the app; the
	// treadmill does not report its own.
	Light Light `json:"light"`
}

const DefaultPort = 47821

// Defaults are round numbers in miles per hour, the default display unit.
const kmPerMile = 1.609344

func Default() Config {
	return Config{
		Port:     DefaultPort,
		Units:    "imperial",
		Limits:   Limits{MinSpeedKmh: 1 * kmPerMile, MaxSpeedKmh: 4 * kmPerMile, MinInclinePct: 0, MaxInclinePct: 6, CooldownSec: 10},
		Overlay:  DefaultOverlay(),
		Profile:  Profile{WeightKg: 75, MaxHeartRate: 180},
		Cooldown: Cooldown{DurationSec: 180, EndSpeedKmh: 1.5 * kmPerMile, StopAtEnd: true},
		Strava:   Strava{SportType: "Walk"},
		Light:    Light{Effect: 1, Color: "#2b73ff"},
		Programs: []Program{{
			ID: "intervals", Name: "Walk intervals", Rounds: 4,
			Steps: []ProgramStep{
				{DurationSec: 180, SpeedKmh: 2.5 * kmPerMile},
				{DurationSec: 60, SpeedKmh: 3.5 * kmPerMile},
			},
		}},
		Actions: []Action{
			{ID: "speed-up", Name: "Treadmill: speed up", Enabled: true, Type: SpeedDelta, Value: 0.5 * kmPerMile, DurationSec: 60, CooldownSec: 30, Cost: 500},
			{ID: "slow-down", Name: "Treadmill: slow down", Enabled: true, Type: SpeedDelta, Value: -0.5 * kmPerMile, DurationSec: 60, CooldownSec: 30, Cost: 300},
			{ID: "incline-up", Name: "Treadmill: raise incline", Enabled: true, Type: InclineDelta, Value: 2, DurationSec: 120, CooldownSec: 30, Cost: 500},
			{ID: "incline-down", Name: "Treadmill: lower incline", Enabled: true, Type: InclineDelta, Value: -2, DurationSec: 0, CooldownSec: 30, Cost: 300},
		},
	}
}

// Store is a concurrency-safe, file-backed Config.
type Store struct {
	mu   sync.Mutex
	path string
	cfg  Config
}

// Open loads the config from dir, or from the user config directory when dir
// is empty. A missing file yields the defaults.
func Open(dir string) (*Store, error) {
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(base, "StreamTreadmill")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{path: filepath.Join(dir, "config.json"), cfg: Default()}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &s.cfg); err != nil {
		return nil, err
	}
	if s.cfg.Port == 0 {
		s.cfg.Port = DefaultPort
	}
	return s, nil
}

// Dir is the directory holding the config file.
func (s *Store) Dir() string { return filepath.Dir(s.path) }

// Get returns a copy of the current config.
func (s *Store) Get() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.cfg
	c.Actions = append([]Action(nil), s.cfg.Actions...)
	c.Programs = make([]Program, len(s.cfg.Programs))
	for i, p := range s.cfg.Programs {
		p.Steps = append([]ProgramStep(nil), p.Steps...)
		c.Programs[i] = p
	}
	c.Hotkeys = maps.Clone(s.cfg.Hotkeys)
	return c
}

// Update applies fn to the config and writes it to disk.
func (s *Store) Update(fn func(*Config)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.cfg)
	b, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
