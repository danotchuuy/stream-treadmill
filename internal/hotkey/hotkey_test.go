package hotkey

import "testing"

func TestParse(t *testing.T) {
	good := map[string][2]uint32{
		"Ctrl+Alt+P":       {modCtrl | modAlt, 0x50},
		"ctrl + shift + 7": {modCtrl | modShift, 0x37},
		"F9":               {0, 0x78},
		"Shift+F24":        {modShift, 0x87},
		"Numpad0":          {0, 0x60},
		"NumpadAdd":        {0, 0x6B},
		"Win+Up":           {modWin, 0x26},
		"Alt+Space":        {modAlt, 0x20},
		"Pause":            {0, 0x13},
	}
	for combo, want := range good {
		mods, vk, err := Parse(combo)
		if err != nil || mods != want[0] || vk != want[1] {
			t.Errorf("%q: got %#x %#x %v, want %#x %#x", combo, mods, vk, err, want[0], want[1])
		}
	}
	// A bare letter, or Shift alone, would swallow ordinary typing.
	for _, combo := range []string{"P", "Shift+P", "Space", "", "Ctrl+", "Ctrl+Alt", "Hyper+P", "F25", "Ctrl+Escape"} {
		if _, _, err := Parse(combo); err == nil {
			t.Errorf("%q should be refused", combo)
		}
	}
}
