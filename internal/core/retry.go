package core

import (
	"fmt"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/diag"
)

// retry is one device kind's automatic reconnection after a dropped link.
type retry struct {
	attempt int
	timer   *time.Timer
}

// retryDelays are the waits before each attempt; the last one repeats.
var retryDelays = []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second, 15 * time.Second, 30 * time.Second}

// maxRetries is where the app gives up: about twenty minutes of trying.
const maxRetries = 40

func (a *App) deviceStateLocked(kind string) *DeviceState {
	if kind == "hrm" {
		return &a.st.HRM
	}
	return &a.st.Treadmill
}

// cancelRetryLocked stops reconnecting a device kind by itself.
func (a *App) cancelRetryLocked(kind string) {
	if r := a.retries[kind]; r != nil {
		r.timer.Stop()
		delete(a.retries, kind)
	}
	if ds := a.deviceStateLocked(kind); ds.Status != "connecting" {
		ds.Retry = 0
	}
}

// scheduleRetryLocked arranges the given attempt at reconnecting the
// remembered device of a kind, after a dropped link or a failed attempt.
func (a *App) scheduleRetryLocked(kind string, attempt int) {
	a.cancelRetryLocked(kind)
	d := a.Store.Get().Devices
	saved := d.Treadmill
	if kind == "hrm" {
		saved = d.HRM
	}
	ds := a.deviceStateLocked(kind)
	switch {
	case d.NoRetry || saved.Name == "":
		return
	case attempt > maxRetries:
		ds.Error = fmt.Sprintf("gave up reconnecting after %d attempts; use Reconnect to try again", maxRetries)
		diag.Printf("%s: gave up reconnecting", kind)
		return
	}
	delay := retryDelays[min(attempt, len(retryDelays))-1]
	r := &retry{attempt: attempt}
	r.timer = time.AfterFunc(delay, func() {
		a.mu.Lock()
		current := a.retries[kind] == r
		a.mu.Unlock()
		if !current {
			return
		}
		if kind == "hrm" {
			a.connectHRM(saved.Address, saved.Name, true, attempt)
		} else {
			a.connectTreadmill(saved.Address, saved.Name, true, attempt)
		}
	})
	a.retries[kind] = r
	ds.Retry = attempt
	diag.Printf("%s: reconnecting in %s (attempt %d)", kind, delay, attempt)
}
