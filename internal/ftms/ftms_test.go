package ftms

import (
	"bytes"
	"testing"
)

func TestParseTreadmillData(t *testing.T) {
	// flags 0x058C: speed, distance, incline, energy, heart rate, elapsed.
	p := []byte{
		0x8C, 0x05,
		0xF4, 0x01, // 5.00 km/h
		0xE8, 0x03, 0x00, // 1000 m
		0x19, 0x00, 0x00, 0x00, // 2.5 %, ramp angle
		0x2A, 0x00, 0x00, 0x00, 0x00, // 42 kcal
		0x78,       // 120 bpm
		0x3C, 0x00, // 60 s
	}
	d, err := ParseTreadmillData(p)
	if err != nil {
		t.Fatal(err)
	}
	if *d.SpeedKmh != 5 || *d.DistanceM != 1000 || *d.InclinePct != 2.5 ||
		*d.EnergyKcal != 42 || *d.HeartRate != 120 || *d.ElapsedSec != 60 {
		t.Fatalf("unexpected decode: %+v", d)
	}
}

func TestParseTreadmillDataMoreDataAndNegativeIncline(t *testing.T) {
	// More Data set: no speed. Incline -1.5 %.
	d, err := ParseTreadmillData([]byte{0x09, 0x00, 0xF1, 0xFF, 0x00, 0x00})
	if err != nil {
		t.Fatal(err)
	}
	if d.SpeedKmh != nil || *d.InclinePct != -1.5 {
		t.Fatalf("unexpected decode: %+v", d)
	}
}

func TestParseTreadmillDataShort(t *testing.T) {
	if _, err := ParseTreadmillData([]byte{0x04, 0x00, 0x01}); err == nil {
		t.Fatal("expected error for truncated packet")
	}
}

func TestHeartRate(t *testing.T) {
	if v, _ := ParseHeartRate([]byte{0x00, 0x48}); v != 72 {
		t.Fatal(v)
	}
	if v, _ := ParseHeartRate([]byte{0x01, 0x2C, 0x01}); v != 300 {
		t.Fatal(v)
	}
}

func TestCommands(t *testing.T) {
	if got := SetTargetSpeed(4.83); !bytes.Equal(got, []byte{0x02, 0xE3, 0x01}) {
		t.Fatalf("% x", got)
	}
	if got := SetTargetInclination(-1.5); !bytes.Equal(got, []byte{0x03, 0xF1, 0xFF}) {
		t.Fatalf("% x", got)
	}
	if !bytes.Equal(StartOrResume(), []byte{0x07}) || !bytes.Equal(Stop(), []byte{0x08, 0x01}) ||
		!bytes.Equal(Pause(), []byte{0x08, 0x02}) {
		t.Fatal("start/stop encoding")
	}
	r, ok := ParseResponse([]byte{0x80, 0x02, 0x01})
	if !ok || r.RequestOp != OpSetSpeed || r.Err() != nil {
		t.Fatalf("%+v", r)
	}
	r, _ = ParseResponse([]byte{0x80, 0x02, 0x05})
	if r.Err() == nil {
		t.Fatal("expected control-not-permitted error")
	}
}

func TestRanges(t *testing.T) {
	s, _ := ParseSpeedRange([]byte{0x64, 0x00, 0x40, 0x06, 0x0A, 0x00})
	if s.Min != 1 || s.Max != 16 || s.Step != 0.1 {
		t.Fatalf("%+v", s)
	}
	i, _ := ParseInclinationRange([]byte{0xE2, 0xFF, 0x96, 0x00, 0x05, 0x00})
	if i.Min != -3 || i.Max != 15 || i.Step != 0.5 {
		t.Fatalf("%+v", i)
	}
}
