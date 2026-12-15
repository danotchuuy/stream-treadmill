// Package urevo encodes and decodes the vendor protocol UREVO treadmills
// speak on Bluetooth service 0xFFF0: commands are written to 0xFFF2, and
// replies and a status report every second arrive as notifications on 0xFFF1.
//
// It was worked out from captures of the UREVO phone app driving a URTM064.
// The treadmill serves either this protocol or FTMS: the first command here
// silences its FTMS notifications until the connection ends.
package urevo

import (
	"errors"
	"fmt"
	"math"
)

// Bluetooth identifiers.
const (
	Service    uint16 = 0xFFF0
	CharNotify uint16 = 0xFFF1
	CharWrite  uint16 = 0xFFF2
)

// KmPerMile converts the treadmill's miles; it works in tenths of a mile
// per hour and hundredths of a mile whatever units its display shows.
const KmPerMile = 1.609344

// Message groups: the first payload byte.
const (
	groupLight   = 0x40
	groupInfo    = 0x50
	groupStatus  = 0x51
	groupControl = 0x53
)

// Frame wraps a payload for sending: 02, the payload, a check byte, 03.
func Frame(payload ...byte) []byte {
	out := make([]byte, 0, len(payload)+3)
	out = append(out, 0x02)
	out = append(out, payload...)
	return append(out, check(payload), 0x03)
}

func check(payload []byte) byte {
	var sum byte
	for _, b := range payload {
		sum += b
	}
	return sum ^ 0x5a
}

// Unframe returns the payload of a received frame.
func Unframe(p []byte) ([]byte, error) {
	if len(p) < 4 || p[0] != 0x02 || p[len(p)-1] != 0x03 {
		return nil, errors.New("urevo: not a frame")
	}
	payload := p[1 : len(p)-2]
	if check(payload) != p[len(p)-2] {
		return nil, errors.New("urevo: bad check byte")
	}
	return payload, nil
}

// ---- commands ----

// StatusRequest asks for a status report. The treadmill then keeps sending
// one every second by itself.
func StatusRequest() []byte { return Frame(groupStatus) }

// SpeedRangeRequest and InclineRangeRequest ask what the machine supports.
func SpeedRangeRequest() []byte   { return Frame(groupInfo, 0x02) }
func InclineRangeRequest() []byte { return Frame(groupInfo, 0x03) }

// Start begins a new session: the treadmill counts down three seconds and
// then runs at its lowest speed.
func Start() []byte { return Frame(groupControl, 0x01, 0, 0, 0, 0, 0, 0, 0, 0) }

// Resume continues a paused session, after the same countdown.
func Resume() []byte { return Frame(groupControl, 0x09) }

// Pause slows the belt to a halt and keeps the session.
func Pause() []byte { return Frame(groupControl, 0x0a) }

// Stop ends a paused session. The phone app only ever sends it after Pause.
func Stop() []byte { return Frame(groupControl, 0x03) }

// SetTargets sets the speed and the incline together; there is no command
// for one alone.
func SetTargets(kmh, inclinePct float64) []byte {
	return Frame(groupControl, 0x02, SpeedUnits(kmh), InclineUnits(inclinePct))
}

// SpeedUnits converts km/h to the treadmill's tenths of a mile per hour.
func SpeedUnits(kmh float64) byte { return unit(kmh / KmPerMile * 10) }

// InclineUnits converts percent to the treadmill's tenths of a percent.
func InclineUnits(pct float64) byte { return unit(pct * 10) }

func unit(v float64) byte { return byte(math.Max(0, math.Min(255, math.Round(v)))) }

// Light effects.
const (
	LightColor    byte = 0x01 // one steady colour
	LightRainbow  byte = 0x03
	LightGradient byte = 0x04
	LightFollow   byte = 0x07 // follows the running belt
)

// LightEffects lists the effects, for validation.
var LightEffects = []byte{LightColor, LightRainbow, LightGradient, LightFollow}

// SetLight sets the light strip's effect. The colour only matters for
// LightColor; the app sends black with the others.
func SetLight(effect, r, g, b byte) []byte {
	if effect != LightColor {
		r, g, b = 0, 0, 0
	}
	return Frame(groupLight, 0x00, r, g, b, effect)
}

// Switches the treadmill keeps, as bits of the byte in a Switches reply.
const (
	SwitchBeep  byte = 0x01
	SwitchLight byte = 0x04 // the light strip as a whole
)

// SwitchesRequest asks which switches are on.
func SwitchesRequest() []byte { return Frame(groupLight, 0x02) }

// ToggleSwitch flips one switch; the reply carries the new state of all.
func ToggleSwitch(which byte) []byte {
	p := make([]byte, 17)
	p[0], p[1], p[2] = groupLight, 0x03, which
	return Frame(p...)
}

// ---- replies ----

// State is what the treadmill is doing.
type State byte

const (
	Idle      State = 0x00
	Ended     State = 0x01 // a session just finished; Idle follows
	Countdown State = 0x02
	Running   State = 0x03
	Slowing   State = 0x04 // the belt is coming to a halt
	Paused    State = 0x0a
)

func (s State) String() string {
	switch s {
	case Idle:
		return "idle"
	case Ended:
		return "ended"
	case Countdown:
		return "countdown"
	case Running:
		return "running"
	case Slowing:
		return "slowing"
	case Paused:
		return "paused"
	}
	return fmt.Sprintf("state 0x%02x", byte(s))
}

// Status is one status report.
type Status struct {
	State State
	// Countdown is the seconds left before the belt starts.
	Countdown int
	// The rest is reported while a session exists (running, slowing,
	// paused, ended); HasSession says whether it was.
	HasSession bool
	SpeedKmh   float64
	InclinePct float64
	TimeSec    int
	DistanceM  float64 // in steps of a hundredth of a mile
	EnergyKcal float64 // in steps of a tenth
}

// Reply is a decoded notification. Exactly one of the pointer fields is set
// for the kinds this package understands; Ack is set for an echoed command.
type Reply struct {
	Status   *Status
	Speed    *Range // km/h
	Incline  *Range // percent
	Switches *byte
	// Ack holds the first two payload bytes of an acknowledged command.
	Ack [2]byte
}

// Range is a supported range.
type Range struct{ Min, Max float64 }

// Parse decodes one notification from 0xFFF1.
func Parse(p []byte) (Reply, error) {
	b, err := Unframe(p)
	if err != nil {
		return Reply{}, err
	}
	var r Reply
	if len(b) >= 2 {
		r.Ack = [2]byte{b[0], b[1]}
	}
	switch {
	case b[0] == groupStatus && len(b) >= 2:
		s := Status{State: State(b[1])}
		switch {
		case s.State == Countdown && len(b) >= 3:
			s.Countdown = int(b[2])
		case len(b) >= 10:
			u16 := func(i int) float64 { return float64(uint16(b[i]) | uint16(b[i+1])<<8) }
			s.HasSession = true
			s.SpeedKmh = float64(b[2]) / 10 * KmPerMile
			s.InclinePct = float64(b[3]) / 10
			s.TimeSec = int(u16(4))
			s.DistanceM = u16(6) / 100 * KmPerMile * 1000
			s.EnergyKcal = u16(8) / 10
		}
		r.Status = &s
	case b[0] == groupInfo && len(b) >= 4 && b[1] == 0x02:
		r.Speed = &Range{Min: float64(b[3]) / 10 * KmPerMile, Max: float64(b[2]) / 10 * KmPerMile}
	case b[0] == groupInfo && len(b) >= 4 && b[1] == 0x03:
		r.Incline = &Range{Min: float64(b[3]) / 10, Max: float64(b[2]) / 10}
	case b[0] == groupLight && len(b) >= 3 && (b[1] == 0x02 || b[1] == 0x03):
		v := b[2]
		r.Switches = &v
	}
	return r, nil
}
