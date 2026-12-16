// Package hotkey registers system-wide keyboard shortcuts on Windows, so the
// treadmill can be paused or stopped whichever window has the focus.
package hotkey

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Commands are the names a key combination can be bound to.
var Commands = []string{"start", "pause", "stop", "speedUp", "speedDown", "inclineUp", "inclineDown", "viewerControl", "cooldown", "overlay"}

// Modifier bits, as RegisterHotKey takes them.
const (
	modAlt   = 0x1
	modCtrl  = 0x2
	modShift = 0x4
	modWin   = 0x8
)

// Virtual-key codes for the named keys.
var namedKeys = map[string]uint32{
	"space": 0x20, "pageup": 0x21, "pagedown": 0x22, "end": 0x23, "home": 0x24,
	"left": 0x25, "up": 0x26, "right": 0x27, "down": 0x28, "insert": 0x2D, "delete": 0x2E,
	"pause": 0x13, "numpadmultiply": 0x6A, "numpadadd": 0x6B, "numpadsubtract": 0x6D,
	"numpaddecimal": 0x6E, "numpaddivide": 0x6F,
}

// Parse turns a combination such as "Ctrl+Alt+P" or "F9" into Windows
// modifier bits and a virtual-key code. Function and numpad keys may stand
// alone; anything else needs Ctrl, Alt or Win, so that ordinary typing can
// never be swallowed.
func Parse(combo string) (mods, vk uint32, err error) {
	parts := strings.Split(combo, "+")
	standalone := false
	for i, part := range parts {
		p := strings.ToLower(strings.TrimSpace(part))
		if i < len(parts)-1 {
			switch p {
			case "ctrl", "control":
				mods |= modCtrl
			case "alt":
				mods |= modAlt
			case "shift":
				mods |= modShift
			case "win", "meta":
				mods |= modWin
			default:
				return 0, 0, fmt.Errorf("%q is not a modifier key", part)
			}
			continue
		}
		switch {
		case len(p) == 1 && p[0] >= 'a' && p[0] <= 'z':
			vk = uint32(p[0]-'a') + 0x41
		case len(p) == 1 && p[0] >= '0' && p[0] <= '9':
			vk = uint32(p[0]-'0') + 0x30
		case strings.HasPrefix(p, "numpad") && len(p) == 7 && p[6] >= '0' && p[6] <= '9':
			vk, standalone = uint32(p[6]-'0')+0x60, true
		case strings.HasPrefix(p, "f") && len(p) > 1:
			n, err := strconv.Atoi(p[1:])
			if err != nil || n < 1 || n > 24 {
				return 0, 0, fmt.Errorf("%q is not a key this app can bind", part)
			}
			vk, standalone = uint32(n-1)+0x70, true
		default:
			code, ok := namedKeys[p]
			if !ok {
				return 0, 0, fmt.Errorf("%q is not a key this app can bind", part)
			}
			vk, standalone = code, strings.HasPrefix(p, "numpad") || p == "pause"
		}
	}
	if !standalone && mods&(modCtrl|modAlt|modWin) == 0 {
		return 0, 0, errors.New("add Ctrl, Alt or Win to this key")
	}
	return mods, vk, nil
}

// Status is what the settings page shows about the hotkeys.
type Status struct {
	// Supported is false where system-wide hotkeys are unavailable.
	Supported bool     `json:"supported"`
	Commands  []string `json:"commands"`
	// Errors maps a command to why its combination could not be registered,
	// typically because another program has it.
	Errors map[string]string `json:"errors"`
}
