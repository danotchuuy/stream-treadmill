// Package treadmill talks to treadmills and heart rate monitors: real ones
// over Bluetooth LE (FTMS) and a simulated one for testing without hardware.
package treadmill

import "github.com/danotchuuy/stream-treadmill/internal/ftms"

// Sample is one telemetry update. Nil fields were not reported.
type Sample struct {
	SpeedKmh   *float64
	InclinePct *float64
	DistanceM  *float64 // machine's own running total
	EnergyKcal *int     // machine's own running total
	HeartRate  *int
}

// Info describes a connected treadmill.
type Info struct {
	Name      string
	Simulated bool
	// Zero-valued ranges mean the machine did not report one.
	Speed   ftms.Range
	Incline ftms.Range
}

// Handlers receive events from a device. They are called from the device's
// own goroutines and must not block for long.
type Handlers struct {
	OnSample func(Sample)
	// OnClosed is called once when the link drops unexpectedly. It is not
	// called after Close.
	OnClosed func(error)
}

// Device is a connected, controllable treadmill.
type Device interface {
	Info() Info
	SetSpeed(kmh float64) error
	SetIncline(pct float64) error
	// Start starts or resumes the belt, Pause halts it keeping the session,
	// and Stop halts it and ends the session.
	Start() error
	Pause() error
	Stop() error
	Close() error
}
