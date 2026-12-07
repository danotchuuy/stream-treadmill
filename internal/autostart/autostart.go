// Package autostart controls whether the app starts when the user signs in
// to Windows, through the per-user Run key in the registry.
package autostart

// valueName is the entry's name under the Run key.
const valueName = "StreamTreadmill"

// Status reports whether start-up launching is possible on this system and
// whether it is switched on.
type Status struct {
	Supported bool `json:"supported"`
	Enabled   bool `json:"enabled"`
}
