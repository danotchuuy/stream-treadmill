package core

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/diag"
	"github.com/danotchuuy/stream-treadmill/internal/twitch"
)

// onTwitchEvent handles what Twitch reports besides reward redemptions.
func (a *App) onTwitchEvent(ev twitch.Event) {
	switch ev.Kind {
	case twitch.Cheer, twitch.Sub, twitch.Gift, twitch.Raid:
		a.Trigger(ev.Kind, ev.User, ev.Amount)
	case twitch.Hype:
		// Progress events repeat the level with every contribution; act
		// once per level, and start over with each new train.
		a.mu.Lock()
		if ev.Text == "begin" {
			a.hypeLevel = 0
		}
		fresh := ev.Amount > a.hypeLevel
		if fresh {
			a.hypeLevel = ev.Amount
		}
		a.mu.Unlock()
		if fresh {
			a.Trigger(twitch.Hype, hypeUser, ev.Amount)
		}
	case twitch.Chat:
		reply := a.ChatReply(ev.Text)
		if reply == "" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := a.Twitch.Say(ctx, reply, ev.MessageID); err != nil {
			diag.Printf("chat: could not reply to %q: %v", ev.Text, err)
		}
	}
}

// pickTrigger chooses the action an event sets off: for bits, gifts and raids
// the enabled action with the highest threshold the amount reaches, for
// subscriptions the first enabled action that asks for them, and for a hype
// train the first enabled action set to exactly that level.
func pickTrigger(actions []config.Action, kind string, amount int) (best config.Action, found bool) {
	bestMin := 0
	for _, act := range actions {
		if !act.Enabled {
			continue
		}
		var threshold int
		switch kind {
		case twitch.Cheer:
			threshold = act.BitsMin
		case twitch.Gift:
			threshold = act.GiftMin
		case twitch.Raid:
			threshold = act.RaidMin
		case twitch.Hype:
			if act.HypeLevel == amount && amount > 0 && !found {
				best, found = act, true
			}
			continue
		case twitch.Sub:
			if act.OnSub && !found {
				best, found = act, true
			}
			continue
		}
		if threshold > 0 && amount >= threshold && threshold > bestMin {
			best, bestMin, found = act, threshold, true
		}
	}
	return best, found
}

// Trigger runs the action mapped to a cheer, subscription or gift, under the
// same rules as a reward redemption. It reports whether one was mapped.
func (a *App) Trigger(kind, user string, amount int) bool {
	act, found := pickTrigger(a.Store.Get().Actions, kind, amount)
	if !found {
		return false
	}
	source := map[string]string{
		twitch.Cheer: fmt.Sprintf("twitch · %d bits", amount),
		twitch.Sub:   "twitch · sub",
		twitch.Gift:  fmt.Sprintf("twitch · %d gift subs", amount),
		twitch.Raid:  fmt.Sprintf("twitch · raid of %d", amount),
		twitch.Hype:  fmt.Sprintf("twitch · hype level %d", amount),
	}[kind]
	_ = a.runLogged(act, true, source, user)
	return true
}

// ---- chat commands ----

const kmPerMile = 1.609344

// chatGap is the least time between two answers to the same command.
var chatGap = 10 * time.Second

var chatCommands = map[string]string{
	"!speed": "speed", "!incline": "incline", "!pace": "pace",
	"!distance": "distance", "!miles": "distance", "!km": "distance",
	"!calories": "calories", "!cals": "calories",
	"!heartrate": "heart", "!hr": "heart", "!bpm": "heart",
	"!treadmill": "stats", "!stats": "stats",
	"!top": "top", "!leaderboard": "top",
}

// ChatCommands lists the commands the app answers, for the settings page.
func ChatCommands() []string {
	return []string{"!treadmill", "!speed", "!incline", "!pace", "!distance", "!calories", "!heartrate", "!top"}
}

// ChatReply returns the answer to a chat message, or "" when it is not one of
// the app's commands, commands are off, or the same one was just answered.
func (a *App) ChatReply(text string) string {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return ""
	}
	cmd, ok := chatCommands[strings.ToLower(fields[0])]
	if !ok || !a.Store.Get().Chat.Enabled {
		return ""
	}
	now := time.Now()
	a.mu.Lock()
	recent := now.Sub(a.chatLast[cmd]) < chatGap
	if !recent {
		a.chatLast[cmd] = now
	}
	a.mu.Unlock()
	if recent {
		return ""
	}

	s := a.Snapshot()
	imperial := s.Units != "metric"
	speed, speedUnit := s.SpeedKmh, "km/h"
	dist, total, distUnit := s.DistanceM/1000, s.TotalDistanceM/1000, "km"
	climb, climbUnit := s.ElevationM, "m"
	if imperial {
		speed, speedUnit = speed/kmPerMile, "mph"
		dist, total, distUnit = dist/kmPerMile, total/kmPerMile, "mi"
		climb, climbUnit = climb/0.3048, "ft"
	}
	pace := "–"
	if speed >= 0.3 {
		sec := int(3600/speed + 0.5)
		pace = fmt.Sprintf("%d:%02d", sec/60, sec%60)
	}
	heart := "no heart rate monitor right now"
	if s.HeartRate > 0 {
		heart = fmt.Sprintf("%d bpm", s.HeartRate)
	}

	if cmd == "top" {
		if len(s.Leaders) == 0 {
			return "Nobody has changed the treadmill yet this stream."
		}
		parts := make([]string, len(s.Leaders))
		for i, l := range s.Leaders {
			parts[i] = fmt.Sprintf("%s (%d)", l.User, l.Count)
		}
		return "Most treadmill actions this stream: " + strings.Join(parts, ", ") + "."
	}
	if s.Treadmill.Status != "connected" && cmd != "distance" && cmd != "calories" && cmd != "heart" {
		return "The treadmill isn't connected right now."
	}
	switch cmd {
	case "speed":
		return fmt.Sprintf("Speed: %.1f %s at %.1f%% incline.", speed, speedUnit, s.InclinePct)
	case "incline":
		return fmt.Sprintf("Incline: %.1f%%. Climbed %.0f %s this stream.", s.InclinePct, climb, climbUnit)
	case "pace":
		return fmt.Sprintf("Pace: %s per %s.", pace, distUnit)
	case "distance":
		return fmt.Sprintf("Distance this stream: %.2f %s. All time: %.1f %s.", dist, distUnit, total, distUnit)
	case "calories":
		return fmt.Sprintf("Calories this stream: %.0f kcal.", s.CaloriesKcal)
	case "heart":
		return "Heart rate: " + heart + "."
	}
	return fmt.Sprintf("Treadmill: %.1f %s, %.1f%% incline, %.2f %s walked, %.0f kcal, heart rate %s.",
		speed, speedUnit, s.InclinePct, dist, distUnit, s.CaloriesKcal, heart)
}
