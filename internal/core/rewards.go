package core

import (
	"context"
	"sync"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/diag"
	"github.com/danotchuuy/stream-treadmill/internal/treadmill"
)

// ActionStatus says whether viewers can use an action right now.
type ActionStatus struct {
	Available bool `json:"available"`
	// Reason explains why not, in words fit for the control panel.
	Reason string `json:"reason"`
}

// actionStatusLocked decides whether an action could run for a viewer at this
// moment. Cooldowns are left out: the platform shows those itself.
func (a *App) actionStatusLocked(act config.Action, limits config.Limits) ActionStatus {
	no := func(reason string) ActionStatus { return ActionStatus{Reason: reason} }
	switch {
	case !act.Enabled:
		return no("disabled")
	case !a.st.ViewerControl:
		return no("viewer control is off")
	case a.dev == nil:
		return no("the treadmill is not connected")
	case a.program != nil && a.program.prog.LockViewers:
		return no("a workout program is running")
	}
	if act.Type == config.LightSet {
		if _, ok := a.dev.(treadmill.Lights); !ok {
			return no(errNoLights)
		}
		return ActionStatus{Available: true}
	}
	c, err := describe(act)
	c.guarded = true
	if err == nil {
		_, _, err = a.planLocked(c, limits, a.dev.Info())
	}
	if err != nil {
		return no(err.Error())
	}
	return ActionStatus{Available: true}
}

// rewardSpec is everything the app keeps in step on a platform's reward.
type rewardSpec struct {
	Title    string
	Cost     int
	Cooldown int
	Enabled  bool
}

type rewardKey struct{ platform, id string }

// rewardSync mirrors each action onto the reward the app created for it:
// title, cost, cooldown, and above all visibility, so viewers are only
// offered rewards that would work if redeemed.
type rewardSync struct {
	mu      sync.Mutex
	pushed  map[rewardKey]rewardSpec
	retryAt map[rewardKey]time.Time
}

func (a *App) updateReward(ctx context.Context, k rewardKey, s rewardSpec) error {
	if k.platform == "twitch" {
		return a.Twitch.UpdateReward(ctx, k.id, s.Title, s.Cost, s.Cooldown, s.Enabled)
	}
	return a.Kick.UpdateReward(ctx, k.id, s.Title, s.Cost, s.Enabled)
}

// syncRewards pushes whatever differs from what the platforms last accepted.
// forceHidden hides every reward regardless of state, for shutdown.
func (a *App) syncRewards(ctx context.Context, forceHidden bool) {
	cfg := a.Store.Get()
	st := a.Snapshot()
	connected := map[string]bool{
		"twitch": st.Twitch.State == "connected",
		"kick":   st.Kick.State == "connected",
	}

	r := &a.rewards
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pushed == nil {
		r.pushed, r.retryAt = map[rewardKey]rewardSpec{}, map[rewardKey]time.Time{}
	}
	for _, act := range cfg.Actions {
		spec := rewardSpec{
			Title: act.Name, Cost: max(act.Cost, 1), Cooldown: act.CooldownSec,
			Enabled: st.Actions[act.ID].Available && !forceHidden,
		}
		for _, k := range []rewardKey{{"twitch", act.TwitchRewardID}, {"kick", act.KickRewardID}} {
			if k.id == "" || !connected[k.platform] || r.pushed[k] == spec || time.Now().Before(r.retryAt[k]) {
				continue
			}
			err := a.updateReward(ctx, k, spec)
			if err != nil {
				// Most likely the reward was deleted on the platform. Do
				// not hammer the API; try again in a minute.
				diag.Printf("rewards: %s %q update failed: %v", k.platform, act.Name, err)
				r.retryAt[k] = time.Now().Add(time.Minute)
				continue
			}
			diag.Printf("rewards: %s %q visible=%v cooldown=%ds cost=%d (%s)",
				k.platform, act.Name, spec.Enabled, spec.Cooldown, spec.Cost, st.Actions[act.ID].Reason)
			r.pushed[k] = spec
			delete(r.retryAt, k)
		}
	}
}

// rewardLoop keeps rewards in step with the app for as long as it runs.
func (a *App) rewardLoop() {
	changed, _ := a.Subscribe()
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-changed:
		case <-tick.C: // targets age out without any state change
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		a.syncRewards(ctx, false)
		cancel()
		time.Sleep(time.Second) // telemetry arrives several times a second
	}
}

// hideRewards hides every reward before the app exits, so viewers cannot
// spend points on something nobody is there to carry out.
func (a *App) hideRewards() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a.syncRewards(ctx, true)
}
