// Package twitch signs in to Twitch with the device code flow (no client
// secret, so it is safe in a desktop app) and listens for channel point
// redemptions over an EventSub WebSocket.
package twitch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/danotchuuy/stream-treadmill/internal/config"
)

const (
	// The first two scopes are what the app has always asked for. The rest
	// came later, for bits, subscription and chat features; a sign-in from
	// before then lacks them and only those features are unavailable.
	scopes = "channel:read:redemptions channel:manage:redemptions " +
		"bits:read channel:read:subscriptions user:read:chat user:write:chat channel:read:hype_train"
	eventSubURL = "wss://eventsub.wss.twitch.tv/ws"
	redeemType  = "channel.channel_points_custom_reward_redemption.add"

	cheerType     = "channel.cheer"
	subType       = "channel.subscribe"
	resubType     = "channel.subscription.message"
	giftType      = "channel.subscription.gift"
	chatType      = "channel.chat.message"
	raidType      = "channel.raid"
	hypeBeginType = "channel.hype_train.begin"
	hypeType      = "channel.hype_train.progress"
	needsNewLogin = "Bits, subscription, hype train and chat features need new permissions: disconnect Twitch here and connect again."
)

// Event kinds.
const (
	Cheer = "cheer"
	Sub   = "sub"
	Gift  = "gift"
	Chat  = "chat"
	Raid  = "raid" // Amount is the number of viewers
	Hype  = "hype" // Amount is the level; Text is "begin" for a new train
)

// Event is something that happened on the channel other than a reward
// redemption.
type Event struct {
	Kind string
	User string
	// Amount is the bits cheered or the number of subs gifted.
	Amount int
	// Text and MessageID are set for chat messages.
	Text      string
	MessageID string
}

// Status is what the UI shows for the Twitch connection.
type Status struct {
	State     string `json:"state"` // disconnected, authorizing, connecting, connected, error
	User      string `json:"user"`
	Error     string `json:"error"`
	UserCode  string `json:"userCode"`
	VerifyURL string `json:"verifyUrl"`
	// Notice is set while connected with something short of full function.
	Notice string `json:"notice"`
}

// HandleFunc runs a redemption. matched is false when no action is mapped to
// the reward, in which case the redemption is left untouched.
type HandleFunc func(rewardID, title, user string) (matched, ok bool, msg string)

type Client struct {
	Store    *config.Store
	Handle   HandleFunc
	OnStatus func(Status)
	// OnEvent receives cheers, subscriptions, gifts and chat messages.
	OnEvent func(Event)

	http   http.Client
	mu     sync.Mutex
	cancel context.CancelFunc
	// notice is only touched by the session goroutine.
	notice string
}

func (c *Client) status(s Status) {
	if c.OnStatus != nil {
		c.OnStatus(s)
	}
}

// restart cancels whatever the client is doing and returns a fresh context.
func (c *Client) restart() context.Context {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		c.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	return ctx
}

// Start connects using saved tokens, if there are any.
func (c *Client) Start() {
	if c.Store.Get().Twitch.RefreshToken == "" {
		c.status(Status{State: "disconnected"})
		return
	}
	go c.run(c.restart())
}

// Logout forgets the tokens and disconnects.
func (c *Client) Logout() {
	c.restart()
	_ = c.Store.Update(func(cfg *config.Config) {
		cfg.Twitch = config.Twitch{ClientID: cfg.Twitch.ClientID}
	})
	c.status(Status{State: "disconnected"})
}

func (c *Client) form(ctx context.Context, endpoint string, v url.Values, out any) error {
	req, _ := http.NewRequestWithContext(ctx, "POST", endpoint, strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(body, &e)
		if e.Message == "" {
			e.Message = res.Status
		}
		return errors.New(e.Message)
	}
	return json.Unmarshal(body, out)
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
}

// Login starts the device code flow. The returned status carries the code the
// user must enter at the verification URL; sign-in completes in the background.
func (c *Client) Login() (Status, error) {
	clientID := c.Store.Get().Twitch.ClientID
	if clientID == "" {
		return Status{}, errors.New("enter your Twitch application's Client ID first")
	}
	ctx := c.restart()
	var dev struct {
		DeviceCode      string `json:"device_code"`
		ExpiresIn       int    `json:"expires_in"`
		Interval        int    `json:"interval"`
		UserCode        string `json:"user_code"`
		VerificationURI string `json:"verification_uri"`
	}
	err := c.form(ctx, "https://id.twitch.tv/oauth2/device", url.Values{"client_id": {clientID}, "scopes": {scopes}}, &dev)
	if err != nil {
		c.status(Status{State: "error", Error: err.Error()})
		return Status{}, fmt.Errorf("twitch sign-in failed: %w", err)
	}
	st := Status{State: "authorizing", UserCode: dev.UserCode, VerifyURL: dev.VerificationURI}
	c.status(st)

	go func() {
		interval := time.Duration(max(dev.Interval, 5)) * time.Second
		deadline := time.Now().Add(time.Duration(dev.ExpiresIn) * time.Second)
		for time.Now().Before(deadline) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(interval):
			}
			var tok tokenResponse
			err := c.form(ctx, "https://id.twitch.tv/oauth2/token", url.Values{
				"client_id":   {clientID},
				"scopes":      {scopes},
				"device_code": {dev.DeviceCode},
				"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
			}, &tok)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				if strings.Contains(err.Error(), "authorization_pending") || strings.Contains(err.Error(), "slow_down") {
					continue
				}
				c.status(Status{State: "error", Error: err.Error()})
				return
			}
			_ = c.Store.Update(func(cfg *config.Config) {
				cfg.Twitch.AccessToken, cfg.Twitch.RefreshToken = tok.AccessToken, tok.RefreshToken
			})
			c.run(ctx)
			return
		}
		c.status(Status{State: "error", Error: "the sign-in code expired; try again"})
	}()
	return st, nil
}

func (c *Client) refresh(ctx context.Context) error {
	t := c.Store.Get().Twitch
	var tok tokenResponse
	err := c.form(ctx, "https://id.twitch.tv/oauth2/token", url.Values{
		"client_id":     {t.ClientID},
		"grant_type":    {"refresh_token"},
		"refresh_token": {t.RefreshToken},
	}, &tok)
	if err != nil {
		return fmt.Errorf("twitch session expired, sign in again (%w)", err)
	}
	return c.Store.Update(func(cfg *config.Config) {
		cfg.Twitch.AccessToken, cfg.Twitch.RefreshToken = tok.AccessToken, tok.RefreshToken
	})
}

type apiError struct {
	Status  int
	Message string
}

func (e *apiError) Error() string { return fmt.Sprintf("twitch: %s (HTTP %d)", e.Message, e.Status) }

// api calls a Helix endpoint, refreshing the access token once on a 401.
func (c *Client) api(ctx context.Context, method, path string, body, out any) error {
	for attempt := 0; ; attempt++ {
		t := c.Store.Get().Twitch
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, "https://api.twitch.tv/helix"+path, rd)
		req.Header.Set("Authorization", "Bearer "+t.AccessToken)
		req.Header.Set("Client-Id", t.ClientID)
		req.Header.Set("Content-Type", "application/json")
		res, err := c.http.Do(req)
		if err != nil {
			return err
		}
		b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		res.Body.Close()
		if res.StatusCode == http.StatusUnauthorized && attempt == 0 {
			if err := c.refresh(ctx); err != nil {
				return err
			}
			continue
		}
		if res.StatusCode >= 300 {
			e := &apiError{Status: res.StatusCode}
			_ = json.Unmarshal(b, e)
			return e
		}
		if out != nil {
			return json.Unmarshal(b, out)
		}
		return nil
	}
}

// CreateReward creates a channel points reward owned by this app, which lets
// the app refund redemptions that could not be carried out.
func (c *Client) CreateReward(ctx context.Context, title string, cost, cooldownSec int) (string, error) {
	t := c.Store.Get().Twitch
	if t.UserID == "" {
		return "", errors.New("connect Twitch first")
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	// Created hidden: the app reveals it once redeeming it would work.
	body := rewardBody(title, cost, cooldownSec, false)
	body["should_redemptions_skip_request_queue"] = false
	err := c.api(ctx, "POST", "/channel_points/custom_rewards?broadcaster_id="+t.UserID, body, &out)
	if err != nil {
		return "", err
	}
	if len(out.Data) == 0 {
		return "", errors.New("twitch returned no reward")
	}
	return out.Data[0].ID, nil
}

func rewardBody(title string, cost, cooldownSec int, enabled bool) map[string]any {
	body := map[string]any{
		"title": title, "cost": max(cost, 1), "is_enabled": enabled,
		"is_global_cooldown_enabled": cooldownSec > 0,
	}
	if cooldownSec > 0 {
		body["global_cooldown_seconds"] = cooldownSec
	}
	return body
}

// UpdateReward changes a reward this app created. A disabled reward is
// hidden from viewers; the cooldown is Twitch's own per-reward cooldown.
func (c *Client) UpdateReward(ctx context.Context, id, title string, cost, cooldownSec int, enabled bool) error {
	t := c.Store.Get().Twitch
	if t.UserID == "" {
		return errors.New("connect Twitch first")
	}
	q := url.Values{"broadcaster_id": {t.UserID}, "id": {id}}
	return c.api(ctx, "PATCH", "/channel_points/custom_rewards?"+q.Encode(), rewardBody(title, cost, cooldownSec, enabled), nil)
}

// run identifies the user and keeps an EventSub session alive until ctx ends.
func (c *Client) run(ctx context.Context) {
	c.status(Status{State: "connecting"})
	var users struct {
		Data []struct {
			ID    string `json:"id"`
			Login string `json:"login"`
		} `json:"data"`
	}
	if err := c.api(ctx, "GET", "/users", nil, &users); err != nil || len(users.Data) == 0 {
		if ctx.Err() == nil {
			if err == nil {
				err = errors.New("twitch returned no user")
			}
			c.status(Status{State: "error", Error: err.Error()})
		}
		return
	}
	me := users.Data[0]
	_ = c.Store.Update(func(cfg *config.Config) { cfg.Twitch.UserID, cfg.Twitch.Login = me.ID, me.Login })

	wsURL, resumed := eventSubURL, false
	backoff := 2 * time.Second
	for ctx.Err() == nil {
		next, err := c.session(ctx, wsURL, resumed, me.ID, me.Login)
		if ctx.Err() != nil {
			return
		}
		if next != "" { // Twitch asked us to move to another server
			wsURL, resumed = next, true
			continue
		}
		var ae *apiError
		if errors.As(err, &ae) && (ae.Status == 401 || ae.Status == 403) || strings.Contains(fmt.Sprint(err), "sign in again") {
			c.status(Status{State: "error", User: me.Login, Error: err.Error()})
			return
		}
		c.status(Status{State: "connecting", User: me.Login, Error: fmt.Sprint(err)})
		wsURL, resumed = eventSubURL, false
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

type wsMessage struct {
	Metadata struct {
		MessageID   string `json:"message_id"`
		MessageType string `json:"message_type"`
	} `json:"metadata"`
	Payload struct {
		Session struct {
			ID               string `json:"id"`
			KeepaliveTimeout int    `json:"keepalive_timeout_seconds"`
			ReconnectURL     string `json:"reconnect_url"`
		} `json:"session"`
		Subscription struct {
			Type string `json:"type"`
		} `json:"subscription"`
		Event struct {
			ID        string `json:"id"`
			UserName  string `json:"user_name"`
			UserLogin string `json:"user_login"`
			Status    string `json:"status"`
			Reward    struct {
				ID    string `json:"id"`
				Title string `json:"title"`
			} `json:"reward"`
			// Cheers and subscriptions.
			Bits   int  `json:"bits"`
			IsGift bool `json:"is_gift"`
			Total  int  `json:"total"`
			// Raids and hype trains.
			RaiderName string `json:"from_broadcaster_user_name"`
			Viewers    int    `json:"viewers"`
			Level      int    `json:"level"`
			// Chat messages. Message is an object here but a plain
			// string on cheers, hence the raw form.
			ChatterName  string          `json:"chatter_user_name"`
			ChatterLogin string          `json:"chatter_user_login"`
			MessageID    string          `json:"message_id"`
			Message      json.RawMessage `json:"message"`
		} `json:"event"`
	} `json:"payload"`
}

// session runs one WebSocket connection. It returns a reconnect URL when
// Twitch asks the client to move, otherwise the error that ended it.
func (c *Client) session(ctx context.Context, wsURL string, resumed bool, userID, login string) (string, error) {
	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	conn, _, err := websocket.Dial(dialCtx, wsURL, nil)
	cancel()
	if err != nil {
		return "", err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1 << 20)

	timeout := 30 * time.Second
	seen := map[string]bool{}
	for {
		readCtx, cancel := context.WithTimeout(ctx, timeout)
		_, data, err := conn.Read(readCtx)
		cancel()
		if err != nil {
			return "", fmt.Errorf("twitch connection dropped: %w", err)
		}
		var m wsMessage
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		switch m.Metadata.MessageType {
		case "session_welcome":
			if s := m.Payload.Session.KeepaliveTimeout; s > 0 {
				timeout = time.Duration(s)*time.Second + 15*time.Second
			}
			if !resumed { // subscriptions carry over when following a reconnect URL
				err := c.api(ctx, "POST", "/eventsub/subscriptions", map[string]any{
					"type": redeemType, "version": "1",
					"condition": map[string]string{"broadcaster_user_id": userID},
					"transport": map[string]string{"method": "websocket", "session_id": m.Payload.Session.ID},
				}, nil)
				if err != nil {
					return "", err
				}
				c.notice = c.subscribeExtras(ctx, userID, m.Payload.Session.ID)
			}
			c.status(Status{State: "connected", User: login, Notice: c.notice})
		case "session_reconnect":
			return m.Payload.Session.ReconnectURL, nil
		case "revocation":
			return "", &apiError{Status: 403, Message: "Twitch revoked the redemption subscription; sign in again"}
		case "notification":
			if seen[m.Metadata.MessageID] {
				continue
			}
			if len(seen) > 500 {
				clear(seen)
			}
			seen[m.Metadata.MessageID] = true
			if m.Payload.Subscription.Type == redeemType {
				go c.redeem(ctx, userID, m)
			} else if ev, ok := toEvent(m); ok && c.OnEvent != nil {
				go c.OnEvent(ev)
			}
		}
	}
}

func (c *Client) redeem(ctx context.Context, userID string, m wsMessage) {
	ev := m.Payload.Event
	user := ev.UserName
	if user == "" {
		user = ev.UserLogin
	}
	matched, ok, _ := c.Handle(ev.Reward.ID, ev.Reward.Title, user)
	if !matched || ev.Status != "unfulfilled" {
		return
	}
	// Fulfil, or refund the points when the action could not run. Twitch only
	// allows this for rewards this app created; other failures are harmless.
	status := "CANCELED"
	if ok {
		status = "FULFILLED"
	}
	q := url.Values{"id": {ev.ID}, "broadcaster_id": {userID}, "reward_id": {ev.Reward.ID}}
	_ = c.api(ctx, "PATCH", "/channel_points/custom_rewards/redemptions?"+q.Encode(), map[string]string{"status": status}, nil)
}

// subscribeExtras subscribes to the events behind the optional features. It
// returns a notice for the user when Twitch refuses, which is what happens
// with a sign-in that predates these features.
func (c *Client) subscribeExtras(ctx context.Context, userID, sessionID string) string {
	notice := ""
	for _, typ := range []string{cheerType, subType, resubType, giftType, chatType, raidType, hypeBeginType, hypeType} {
		cond := map[string]string{"broadcaster_user_id": userID}
		version := "1"
		switch typ {
		case chatType:
			cond["user_id"] = userID
		case raidType:
			cond = map[string]string{"to_broadcaster_user_id": userID}
		case hypeBeginType, hypeType:
			version = "2"
		}
		err := c.api(ctx, "POST", "/eventsub/subscriptions", map[string]any{
			"type": typ, "version": version, "condition": cond,
			"transport": map[string]string{"method": "websocket", "session_id": sessionID},
		}, nil)
		var ae *apiError
		switch {
		case err == nil:
		case errors.As(err, &ae) && (ae.Status == 401 || ae.Status == 403):
			notice = needsNewLogin
		case notice == "":
			notice = fmt.Sprintf("Twitch would not send %s events: %v", typ, err)
		}
	}
	return notice
}

// toEvent converts a cheer, subscription, gift or chat notification.
func toEvent(m wsMessage) (Event, bool) {
	e := m.Payload.Event
	user := e.UserName
	if user == "" {
		user = e.UserLogin
	}
	if user == "" {
		user = "Anonymous" // anonymous cheers and gifts carry no name
	}
	switch m.Payload.Subscription.Type {
	case cheerType:
		return Event{Kind: Cheer, User: user, Amount: e.Bits}, e.Bits > 0
	case subType:
		// Gift recipients are left to the gift event, which names the giver.
		return Event{Kind: Sub, User: user}, !e.IsGift
	case resubType:
		return Event{Kind: Sub, User: user}, true
	case giftType:
		return Event{Kind: Gift, User: user, Amount: e.Total}, e.Total > 0
	case raidType:
		return Event{Kind: Raid, User: e.RaiderName, Amount: e.Viewers}, e.RaiderName != ""
	case hypeBeginType:
		return Event{Kind: Hype, Amount: e.Level, Text: "begin"}, e.Level > 0
	case hypeType:
		return Event{Kind: Hype, Amount: e.Level}, e.Level > 0
	case chatType:
		var msg struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(e.Message, &msg)
		name := e.ChatterName
		if name == "" {
			name = e.ChatterLogin
		}
		return Event{Kind: Chat, User: name, Text: msg.Text, MessageID: e.MessageID}, msg.Text != ""
	}
	return Event{}, false
}

// Say posts a chat message as the signed-in broadcaster, as a reply to
// replyTo when that is not empty.
func (c *Client) Say(ctx context.Context, text, replyTo string) error {
	t := c.Store.Get().Twitch
	if t.UserID == "" {
		return errors.New("connect Twitch first")
	}
	body := map[string]string{"broadcaster_id": t.UserID, "sender_id": t.UserID, "message": text}
	if replyTo != "" {
		body["reply_parent_message_id"] = replyTo
	}
	return c.api(ctx, "POST", "/chat/messages", body, nil)
}
