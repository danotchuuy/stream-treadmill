package urevo

import (
	"encoding/hex"
	"math"
	"testing"
)

func h(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Every expected frame below was sent by the UREVO phone app to a URTM064.
func TestCommandsMatchTheApp(t *testing.T) {
	for name, c := range map[string]struct {
		got  []byte
		want string
	}{
		"status":          {StatusRequest(), "02510b03"},
		"speed range":     {SpeedRangeRequest(), "0250020803"},
		"incline range":   {InclineRangeRequest(), "0250030903"},
		"start":           {Start(), "02530100000000000000000e03"},
		"resume":          {Resume(), "0253090603"},
		"pause":           {Pause(), "02530a0703"},
		"stop":            {Stop(), "0253030c03"},
		"1.0 mph":         {SetTargets(1.0*KmPerMile, 0), "0253020a000503"},
		"1.4 mph":         {SetTargets(1.4*KmPerMile, 0), "0253020e003903"},
		"1.0 mph, 4 %":    {SetTargets(1.0*KmPerMile, 4), "0253020a28dd03"},
		"1.1 mph, 1 %":    {SetTargets(1.1*KmPerMile, 1), "0253020b0a3003"},
		"blue":            {SetLight(LightColor, 0x2b, 0x73, 0xff), "0240002b73ff018403"},
		"red":             {SetLight(LightColor, 0xff, 0, 0), "024000ff0000011a03"},
		"rainbow":         {SetLight(LightRainbow, 9, 9, 9), "024000000000031903"},
		"gradient":        {SetLight(LightGradient, 0, 0, 0), "024000000000041e03"},
		"follow the belt": {SetLight(LightFollow, 0, 0, 0), "024000000000071d03"},
		"switches":        {SwitchesRequest(), "0240021803"},
		"toggle beep":     {ToggleSwitch(SwitchBeep), "0240030100000000000000000000000000001e03"},
		"toggle light":    {ToggleSwitch(SwitchLight), "0240030400000000000000000000000000001d03"},
	} {
		if hex.EncodeToString(c.got) != c.want {
			t.Errorf("%s: got %x, want %s", name, c.got, c.want)
		}
	}
}

func TestParse(t *testing.T) {
	near := func(a, b float64) bool { return math.Abs(a-b) < 0.005 }

	r, err := Parse(h(t, "025100000b03"))
	if err != nil || r.Status == nil || r.Status.State != Idle || r.Status.HasSession {
		t.Fatalf("idle: %+v %v", r.Status, err)
	}
	r, _ = Parse(h(t, "025102030c03"))
	if r.Status.State != Countdown || r.Status.Countdown != 3 {
		t.Fatalf("countdown: %+v", r.Status)
	}
	// Running at 1.0 mph and 4 %, 12 s in.
	r, _ = Parse(h(t, "0251030a280c00000004000200000000000900360611314503"))
	s := r.Status
	if s.State != Running || !s.HasSession || !near(s.SpeedKmh, 1.609) || s.InclinePct != 4 || s.TimeSec != 12 || s.EnergyKcal != 0.4 {
		t.Fatalf("running: %+v", s)
	}
	// Paused after 99 s: 0.02 mi and 3.5 kcal.
	r, _ = Parse(h(t, "02510a00006300020023000400000000000900360611313403"))
	s = r.Status
	if s.State != Paused || s.SpeedKmh != 0 || s.TimeSec != 99 || !near(s.DistanceM, 32.19) || s.EnergyKcal != 3.5 {
		t.Fatalf("paused: %+v", s)
	}
	r, _ = Parse(h(t, "02510408006300020023000400000000000900360611312a03"))
	if r.Status.State != Slowing || !near(r.Status.SpeedKmh, 0.8*KmPerMile) {
		t.Fatalf("slowing: %+v", r.Status)
	}

	r, _ = Parse(h(t, "0250022806da03"))
	if r.Speed == nil || !near(r.Speed.Min, 0.6*KmPerMile) || !near(r.Speed.Max, 4*KmPerMile) {
		t.Fatalf("speed range: %+v", r.Speed)
	}
	r, _ = Parse(h(t, "0250038c005f6403"))
	if r.Incline == nil || r.Incline.Min != 0 || r.Incline.Max != 14 {
		t.Fatalf("incline range: %+v", r.Incline)
	}
	r, _ = Parse(h(t, "0240020d00000000000000000000000000001503"))
	if r.Switches == nil || *r.Switches&SwitchBeep == 0 || *r.Switches&SwitchLight == 0 {
		t.Fatalf("switches: %+v", r.Switches)
	}
	r, _ = Parse(h(t, "0240030900000000000000000000000000001603")) // light strip turned off
	if r.Switches == nil || *r.Switches&SwitchLight != 0 || *r.Switches&SwitchBeep == 0 {
		t.Fatalf("switches after toggle: %+v", r.Switches)
	}
	r, _ = Parse(h(t, "0253020a000503"))
	if r.Ack != [2]byte{0x53, 0x02} || r.Status != nil {
		t.Fatalf("ack: %+v", r)
	}
	r, _ = Parse(h(t, "024000011b03"))
	if r.Ack != [2]byte{0x40, 0x00} || r.Switches != nil {
		t.Fatalf("light ack: %+v", r)
	}

	for _, bad := range []string{"", "0251", "025100000c03", "015100000b03", "025100000b04"} {
		if _, err := Parse(h(t, bad)); err == nil {
			t.Errorf("Parse(%q) should fail", bad)
		}
	}
}
