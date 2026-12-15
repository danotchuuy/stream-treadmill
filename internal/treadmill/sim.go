package treadmill

import (
	"math"
	"sync"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/ftms"
)

// Sim is a simulated treadmill that ramps towards its targets the way a real
// belt does, so the whole app can be exercised without hardware.
type Sim struct {
	mu            sync.Mutex
	speed, target float64
	incline, incT float64
	distance      float64
	resume        float64 // speed to return to after a pause
	stop          chan struct{}
	once          sync.Once
	// The simulated light strip and beeper, so those controls can be tried.
	stripOff, beepOff bool
	// countdown is the half-second ticks left before a started belt moves,
	// and pending the speed it then goes to.
	countdown int
	pending   float64
}

// NewSim starts a simulated treadmill walking at 4 km/h.
func NewSim(h Handlers) *Sim {
	s := &Sim{speed: 4, target: 4, stop: make(chan struct{})}
	go s.run(h)
	return s
}

func approach(cur, target, step float64) float64 {
	if math.Abs(target-cur) <= step {
		return target
	}
	if target > cur {
		return cur + step
	}
	return cur - step
}

func (s *Sim) run(h Handlers) {
	const tick = 500 * time.Millisecond
	t := time.NewTicker(tick)
	defer t.Stop()
	hr := 95.0
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
		}
		s.mu.Lock()
		if s.countdown > 0 {
			if s.countdown--; s.countdown == 0 {
				s.target = s.pending
			}
		}
		left := (s.countdown + 1) / 2
		s.speed = approach(s.speed, s.target, 0.25)
		s.incline = approach(s.incline, s.incT, 0.5)
		s.distance += s.speed / 3.6 * tick.Seconds()
		speed, incline, dist := s.speed, s.incline, s.distance
		s.mu.Unlock()

		wantHR := 70 + speed*9 + incline*3
		hr += (wantHR - hr) * 0.03
		bpm := int(math.Round(hr))
		if h.OnSample != nil {
			h.OnSample(Sample{SpeedKmh: &speed, InclinePct: &incline, DistanceM: &dist, HeartRate: &bpm, Countdown: &left})
		}
	}
}

func (s *Sim) Info() Info {
	return Info{
		Name:      "Simulated treadmill",
		Simulated: true,
		Speed:     ftms.Range{Min: 1, Max: 16, Step: 0.1},
		Incline:   ftms.Range{Min: 0, Max: 12, Step: 0.5},
	}
}

func (s *Sim) SetSpeed(kmh float64) error {
	s.mu.Lock()
	s.target = kmh
	s.mu.Unlock()
	return nil
}

func (s *Sim) SetIncline(pct float64) error {
	s.mu.Lock()
	s.incT = pct
	s.mu.Unlock()
	return nil
}

func (s *Sim) Start() error {
	s.mu.Lock()
	if s.target < 0.5 && s.countdown == 0 {
		s.pending = 1.6 // real treadmills start at their minimum speed
		if s.resume >= 0.5 {
			s.pending = s.resume // ...or pick up where a pause left off
		}
		s.countdown = 6 // ...after counting down three seconds
	}
	s.resume = 0
	s.mu.Unlock()
	return nil
}

func (s *Sim) Pause() error {
	s.mu.Lock()
	if s.target >= 0.5 {
		s.resume = s.target
	}
	s.target, s.countdown = 0, 0
	s.mu.Unlock()
	return nil
}

func (s *Sim) Stop() error {
	s.mu.Lock()
	s.target, s.resume, s.countdown = 0, 0, 0
	s.mu.Unlock()
	return nil
}

func (s *Sim) Close() error {
	s.once.Do(func() { close(s.stop) })
	return nil
}

func (s *Sim) SetLight(effect, r, g, b byte) error { return nil }

func (s *Sim) SetLightStrip(on bool) error {
	s.mu.Lock()
	s.stripOff = !on
	s.mu.Unlock()
	return nil
}

func (s *Sim) SetBeep(on bool) error {
	s.mu.Lock()
	s.beepOff = !on
	s.mu.Unlock()
	return nil
}

func (s *Sim) Switches() (strip, beep, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.stripOff, !s.beepOff, true
}
