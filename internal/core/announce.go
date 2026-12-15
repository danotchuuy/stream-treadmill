package core

import (
	"context"
	"fmt"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/diag"
)

// Alert kinds besides a viewer action (the empty kind).
const (
	AlertGoal   = "goal"
	AlertRecord = "record"
)

// minRecordM is the least a previous best must be for beating it to count:
// the second session ever is not a record worth announcing.
const minRecordM = 500

// sayInChat posts a message in Twitch chat from the streamer's account.
func (a *App) sayInChat(text string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := a.Twitch.Say(ctx, text, ""); err != nil {
		diag.Printf("chat: could not announce %q: %v", text, err)
	}
}

// announceLocked posts in chat, if Twitch is connected.
func (a *App) announceLocked(text string) {
	if a.st.Twitch.State != "connected" {
		return
	}
	go a.say(text)
}

func speedText(kmh float64, units string) string {
	if units != "metric" {
		return fmt.Sprintf("%.1f mph", kmh/kmPerMile)
	}
	return fmt.Sprintf("%.1f km/h", kmh)
}

func distanceText(m float64, units string) string {
	if units != "metric" {
		return fmt.Sprintf("%.2f mi", m/1000/kmPerMile)
	}
	return fmt.Sprintf("%.2f km", m/1000)
}

// announceActionLocked tells chat what a viewer action did.
func (a *App) announceActionLocked(al Alert) {
	cfg := a.Store.Get()
	if !cfg.Chat.AnnounceActions {
		return
	}
	who := al.User
	if who == "" {
		who = "Someone"
	}
	if al.Kind == AlertLight {
		a.announceLocked(fmt.Sprintf("%s used %s and changed the treadmill's lights.", who, al.Action))
		return
	}
	what, dir := "speed", "up"
	amount := speedText(max(al.Applied, -al.Applied), cfg.Units)
	if al.Incline {
		what, amount = "incline", fmt.Sprintf("%.1f%%", max(al.Applied, -al.Applied))
	}
	if al.Applied < 0 {
		dir = "down"
	}
	text := fmt.Sprintf("%s used %s: %s %s %s", who, al.Action, what, dir, amount)
	if al.DurationSec > 0 {
		text += fmt.Sprintf(" for %d seconds", al.DurationSec)
	}
	a.announceLocked(text + ".")
}

// milestonesLocked notices the session passing a whole mile or kilometre,
// the distance goal, or the longest session on record.
func (a *App) milestonesLocked(cfg config.Config) {
	chat := cfg.Chat.AnnounceMilestones
	unitM, unit := 1000*kmPerMile, "mile"
	if cfg.Units == "metric" {
		unitM, unit = 1000, "km"
	}
	if n := int(a.st.DistanceM / unitM); n != a.sess.units {
		if n > a.sess.units && chat {
			if unit == "mile" && n != 1 {
				unit = "miles"
			}
			a.announceLocked(fmt.Sprintf("%d %s walked this stream!", n, unit))
		}
		a.sess.units = n
	}

	now := time.Now().UnixMilli()
	if goal := cfg.Overlay.GoalDistanceM; goal > 0 && goal != a.sess.goalDone && a.st.DistanceM >= goal {
		a.sess.goalDone = goal
		label := cfg.Overlay.GoalLabel
		if label == "" {
			label = "Goal"
		}
		text := fmt.Sprintf("%s reached: %s!", label, distanceText(goal, cfg.Units))
		a.addAlertLocked(Alert{AtMs: now, Kind: AlertGoal, Text: text})
		if chat {
			a.announceLocked(text)
		}
	}

	// Simulated and test walking set no records.
	if a.sess.simulated || a.sess.test || a.sess.start.IsZero() || a.History == nil || a.sess.recordDone {
		return
	}
	if !a.sess.bestKnown {
		a.sess.best, a.sess.bestKnown = a.History.Longest(a.sess.start.UnixMilli()), true
	}
	if a.sess.best >= minRecordM && a.st.DistanceM > a.sess.best {
		a.sess.recordDone = true
		text := fmt.Sprintf("New record: longest session ever, past %s!", distanceText(a.sess.best, cfg.Units))
		a.addAlertLocked(Alert{AtMs: now, Kind: AlertRecord, Text: text})
		a.logLocked(LogEntry{Platform: "record", User: "you", Action: "Longest session", OK: true, Message: "past " + distanceText(a.sess.best, cfg.Units)})
		if chat {
			a.announceLocked(text)
		}
	}
}
