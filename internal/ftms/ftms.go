// Package ftms encodes and decodes the parts of the Bluetooth Fitness Machine
// Service (FTMS, 0x1826) and Heart Rate Service (0x180D) that a treadmill
// controller needs. It is pure byte handling with no Bluetooth dependency.
package ftms

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// 16-bit assigned numbers.
const (
	ServiceFitnessMachine uint16 = 0x1826
	ServiceHeartRate      uint16 = 0x180D

	CharTreadmillData        uint16 = 0x2ACD
	CharSupportedSpeedRange  uint16 = 0x2AD4
	CharSupportedInclination uint16 = 0x2AD5
	CharControlPoint         uint16 = 0x2AD9
	CharMachineStatus        uint16 = 0x2ADA
	CharHeartRateMeasurement uint16 = 0x2A37
)

// TreadmillData is one decoded Treadmill Data (0x2ACD) notification. Pointer
// fields are nil when the treadmill did not include them in this packet.
type TreadmillData struct {
	SpeedKmh   *float64
	DistanceM  *float64
	InclinePct *float64
	HeartRate  *int
	ElapsedSec *int
	EnergyKcal *int
}

var errShort = errors.New("ftms: packet too short")

type reader struct {
	b   []byte
	err error
}

func (r *reader) take(n int) []byte {
	if r.err != nil {
		return nil
	}
	if len(r.b) < n {
		r.err = errShort
		return nil
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

func (r *reader) u8() int {
	if b := r.take(1); b != nil {
		return int(b[0])
	}
	return 0
}

func (r *reader) u16() int {
	if b := r.take(2); b != nil {
		return int(binary.LittleEndian.Uint16(b))
	}
	return 0
}

func (r *reader) s16() int {
	if b := r.take(2); b != nil {
		return int(int16(binary.LittleEndian.Uint16(b)))
	}
	return 0
}

func (r *reader) u24() int {
	if b := r.take(3); b != nil {
		return int(b[0]) | int(b[1])<<8 | int(b[2])<<16
	}
	return 0
}

// ParseTreadmillData decodes a Treadmill Data characteristic value.
func ParseTreadmillData(p []byte) (TreadmillData, error) {
	var d TreadmillData
	r := &reader{b: p}
	flags := r.u16()
	if r.err != nil {
		return d, r.err
	}
	// Bit 0 is "More Data": instantaneous speed is present when it is 0.
	if flags&0x0001 == 0 {
		v := float64(r.u16()) / 100
		d.SpeedKmh = &v
	}
	if flags&0x0002 != 0 { // average speed
		r.u16()
	}
	if flags&0x0004 != 0 { // total distance, metres
		v := float64(r.u24())
		d.DistanceM = &v
	}
	if flags&0x0008 != 0 { // inclination (0.1 %) and ramp angle (0.1 deg)
		v := float64(r.s16()) / 10
		r.s16()
		d.InclinePct = &v
	}
	if flags&0x0010 != 0 { // positive and negative elevation gain
		r.u16()
		r.u16()
	}
	if flags&0x0020 != 0 { // instantaneous pace
		r.u8()
	}
	if flags&0x0040 != 0 { // average pace
		r.u8()
	}
	if flags&0x0080 != 0 { // total energy, energy per hour, energy per minute
		v := r.u16()
		r.u16()
		r.u8()
		if v != 0xFFFF {
			d.EnergyKcal = &v
		}
	}
	if flags&0x0100 != 0 {
		v := r.u8()
		d.HeartRate = &v
	}
	if flags&0x0200 != 0 { // metabolic equivalent
		r.u8()
	}
	if flags&0x0400 != 0 {
		v := r.u16()
		d.ElapsedSec = &v
	}
	if r.err != nil {
		return TreadmillData{}, r.err
	}
	return d, nil
}

// ParseHeartRate decodes a Heart Rate Measurement (0x2A37) value into bpm.
func ParseHeartRate(p []byte) (int, error) {
	if len(p) < 2 {
		return 0, errShort
	}
	if p[0]&0x01 == 0 {
		return int(p[1]), nil
	}
	if len(p) < 3 {
		return 0, errShort
	}
	return int(binary.LittleEndian.Uint16(p[1:3])), nil
}

// Range is a supported range reported by the machine, in km/h or percent.
type Range struct {
	Min, Max, Step float64
}

// ParseSpeedRange decodes Supported Speed Range (0x2AD4).
func ParseSpeedRange(p []byte) (Range, error) {
	if len(p) < 6 {
		return Range{}, errShort
	}
	return Range{
		Min:  float64(binary.LittleEndian.Uint16(p[0:2])) / 100,
		Max:  float64(binary.LittleEndian.Uint16(p[2:4])) / 100,
		Step: float64(binary.LittleEndian.Uint16(p[4:6])) / 100,
	}, nil
}

// ParseInclinationRange decodes Supported Inclination Range (0x2AD5).
func ParseInclinationRange(p []byte) (Range, error) {
	if len(p) < 6 {
		return Range{}, errShort
	}
	return Range{
		Min:  float64(int16(binary.LittleEndian.Uint16(p[0:2]))) / 10,
		Max:  float64(int16(binary.LittleEndian.Uint16(p[2:4]))) / 10,
		Step: float64(binary.LittleEndian.Uint16(p[4:6])) / 10,
	}, nil
}

// Control point op codes.
const (
	OpRequestControl byte = 0x00
	OpSetSpeed       byte = 0x02
	OpSetInclination byte = 0x03
	OpStartOrResume  byte = 0x07
	OpStopOrPause    byte = 0x08
	OpResponse       byte = 0x80
)

// RequestControl must be written before any other control point command.
func RequestControl() []byte { return []byte{OpRequestControl} }

// SetTargetSpeed encodes a Set Target Speed command (0.01 km/h resolution).
func SetTargetSpeed(kmh float64) []byte {
	v := uint16(math.Round(math.Max(0, math.Min(kmh, 655.35)) * 100))
	return []byte{OpSetSpeed, byte(v), byte(v >> 8)}
}

// SetTargetInclination encodes a Set Target Inclination command (0.1 %).
func SetTargetInclination(pct float64) []byte {
	v := uint16(int16(math.Round(math.Max(-3276.8, math.Min(pct, 3276.7)) * 10)))
	return []byte{OpSetInclination, byte(v), byte(v >> 8)}
}

// StartOrResume starts the belt.
func StartOrResume() []byte { return []byte{OpStartOrResume} }

// Stop stops the belt and ends the session (parameter 0x01; 0x02 would pause).
func Stop() []byte { return []byte{OpStopOrPause, 0x01} }

// Pause stops the belt but keeps the session, so StartOrResume continues it.
func Pause() []byte { return []byte{OpStopOrPause, 0x02} }

// Response is a decoded control point indication.
type Response struct {
	RequestOp byte
	Result    byte
}

// ParseResponse decodes a control point indication (0x80, request op, result).
func ParseResponse(p []byte) (Response, bool) {
	if len(p) < 3 || p[0] != OpResponse {
		return Response{}, false
	}
	return Response{RequestOp: p[1], Result: p[2]}, true
}

// Err returns nil when the machine reported success.
func (r Response) Err() error {
	switch r.Result {
	case 0x01:
		return nil
	case 0x02:
		return errors.New("treadmill does not support this command")
	case 0x03:
		return errors.New("treadmill rejected the value as out of range")
	case 0x04:
		return errors.New("treadmill could not carry out the command")
	case 0x05:
		return errors.New("treadmill has not granted control to this app")
	}
	return fmt.Errorf("treadmill returned result code 0x%02x", r.Result)
}
