// Package kick signs in to Kick with OAuth 2.1 + PKCE and watches for channel
// reward redemptions.
//
// Kick only pushes events to public webhooks, which a desktop app cannot
// receive, so this polls the pending-redemptions endpoint instead and then
// accepts or rejects each redemption it handled.
package kick

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/config"
)

const (
	scopes       = "user:read channel:rewards:read channel:rewards:write"
	apiBase      = "https://api.kick.com/public/v1"
	authBase     = "https://id.kick.com"
	pollInterval = 3 * time.Second
)

type Status struct {
	State string `json:"state"` // disconnected, authorizing, connecting, connected, error
	User  string `json:"user"`
	Error string `json:"error"`
}

type HandleFunc func(rewardID, title, user string) (matched, ok bool, msg string)

type Client struct {
	Store    *config.Store
	Handle   HandleFunc
	OnStatus func(Status)
	// RedirectURI must exactly match the one registered in the Kick app.
	RedirectURI string

	http     http.Client
	mu       sync.Mutex
	cancel   context.CancelFunc
	state    string
	verifier string
}

func (c *Client) status(s Status) {
	if c.OnStatus != nil {
		c.OnStatus(s)
	}
}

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

func (c *Client) Start() {
	if c.Store.Get().Kick.RefreshToken == "" {
		c.status(Status{State: "disconnected"})
		return
	}
	go c.run(c.restart())
}

func (c *Client) Logout() {
	c.restart()
	_ = c.Store.Update(func(cfg *config.Config) {
		cfg.Kick = config.Kick{ClientID: cfg.Kick.ClientID, ClientSecret: cfg.Kick.ClientSecret}
	})
	c.status(Status{State: "disconnected"})
}

func randomString() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Login returns the URL the user must open in a browser to authorise the app.
func (c *Client) Login() (string, error) {
	k := c.Store.Get().Kick
	if k.ClientID == "" || k.ClientSecret == "" {
		return "", errors.New("enter your Kick app's Client ID and Client Secret first")
	}
	c.restart()
	c.mu.Lock()
	c.state, c.verifier = randomString(), randomString()
	state, verifier := c.state, c.verifier
	c.mu.Unlock()
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"client_id":             {k.ClientID},
		"response_type":         {"code"},
		"redirect_uri":          {c.RedirectURI},
		"state":                 {state},
		"scope":                 {scopes},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
	}
	c.status(Status{State: "authorizing"})
	return authBase + "/oauth/authorize?" + q.Encode(), nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
}

func (c *Client) token(ctx context.Context, v url.Values) error {
	k := c.Store.Get().Kick
	v.Set("client_id", k.ClientID)
	v.Set("client_secret", k.ClientSecret)
	req, _ := http.NewRequestWithContext(ctx, "POST", authBase+"/oauth/token", strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		return fmt.Errorf("kick sign-in failed (HTTP %d): %s", res.StatusCode, strings.TrimSpace(string(body)))
	}
	var tok tokenResponse
	if err := json.Unmarshal(body, &tok); err != nil || tok.AccessToken == "" {
		return errors.New("kick returned no access token")
	}
	return c.Store.Update(func(cfg *config.Config) {
		cfg.Kick.AccessToken = tok.AccessToken
		if tok.RefreshToken != "" {
			cfg.Kick.RefreshToken = tok.RefreshToken
		}
		cfg.Kick.Expiry = time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second)
	})
}

// Callback completes the sign-in started by Login.
func (c *Client) Callback(code, state string) error {
	c.mu.Lock()
	wantState, verifier := c.state, c.verifier
	c.state, c.verifier = "", ""
	c.mu.Unlock()
	if wantState == "" || state != wantState {
		return errors.New("this sign-in link is stale; start again from the app")
	}
	ctx := c.restart()
	err := c.token(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {c.RedirectURI},
		"code_verifier": {verifier},
	})
	if err != nil {
		c.status(Status{State: "error", Error: err.Error()})
		return err
	}
	go c.run(ctx)
	return nil
}

func (c *Client) refresh(ctx context.Context) error {
	err := c.token(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {c.Store.Get().Kick.RefreshToken},
	})
	if err != nil {
		return fmt.Errorf("kick session expired, sign in again (%w)", err)
	}
	return nil
}

var errAuth = errors.New("kick session expired, sign in again")

func (c *Client) api(ctx context.Context, method, path string, body, out any) error {
	for attempt := 0; ; attempt++ {
		k := c.Store.Get().Kick
		if attempt == 0 && !k.Expiry.IsZero() && time.Until(k.Expiry) < time.Minute {
			if err := c.refresh(ctx); err != nil {
				return errors.Join(errAuth, err)
			}
			k = c.Store.Get().Kick
		}
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, apiBase+path, rd)
		req.Header.Set("Authorization", "Bearer "+k.AccessToken)
		req.Header.Set("Content-Type", "application/json")
		res, err := c.http.Do(req)
		if err != nil {
			return err
		}
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
		res.Body.Close()
		if res.StatusCode == http.StatusUnauthorized {
			if attempt > 0 {
				return errAuth
			}
			if err := c.refresh(ctx); err != nil {
				return errors.Join(errAuth, err)
			}
			continue
		}
		if res.StatusCode >= 300 {
			var e struct {
				Message string `json:"message"`
			}
			_ = json.Unmarshal(b, &e)
			if e.Message == "" {
				e.Message = res.Status
			}
			return fmt.Errorf("kick: %s (HTTP %d)", e.Message, res.StatusCode)
		}
		if out != nil && len(b) > 0 {
			return json.Unmarshal(b, out)
		}
		return nil
	}
}

// CreateReward creates a channel reward owned by this app. Redemptions wait
// in the request queue so the app can accept or reject them.
func (c *Client) CreateReward(ctx context.Context, title string, cost int) (string, error) {
	if c.Store.Get().Kick.AccessToken == "" {
		return "", errors.New("connect Kick first")
	}
	if len(title) > 50 {
		return "", errors.New("kick reward titles are limited to 50 characters")
	}
	var out struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	// Created hidden: the app reveals it once redeeming it would work.
	err := c.api(ctx, "POST", "/channels/rewards", map[string]any{
		"title": title, "cost": max(cost, 1), "is_enabled": false,
		"should_redemptions_skip_request_queue": false,
	}, &out)
	if err != nil {
		return "", err
	}
	if out.Data.ID == "" {
		return "", errors.New("kick returned no reward")
	}
	return out.Data.ID, nil
}

// UpdateReward changes a reward this app created. A disabled reward is
// hidden from viewers. Kick has no per-reward cooldown to set.
func (c *Client) UpdateReward(ctx context.Context, id, title string, cost int, enabled bool) error {
	return c.api(ctx, "PATCH", "/channels/rewards/"+url.PathEscape(id), map[string]any{
		"title": title, "cost": max(cost, 1), "is_enabled": enabled,
	}, nil)
}

type pending struct {
	ID, RewardID, Title, User string
}

func (c *Client) pending(ctx context.Context) ([]pending, error) {
	var all []pending
	cursor := ""
	for page := 0; page < 20; page++ {
		path := "/channels/rewards/redemptions?status=pending"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		var out struct {
			Data []struct {
				Reward struct {
					ID    string `json:"id"`
					Title string `json:"title"`
				} `json:"reward"`
				Redemptions []struct {
					ID       string `json:"id"`
					Redeemer struct {
						UserID int64 `json:"user_id"`
					} `json:"redeemer"`
				} `json:"redemptions"`
			} `json:"data"`
			Pagination struct {
				NextCursor string `json:"next_cursor"`
			} `json:"pagination"`
		}
		if err := c.api(ctx, "GET", path, nil, &out); err != nil {
			return nil, err
		}
		for _, g := range out.Data {
			for _, r := range g.Redemptions {
				all = append(all, pending{
					ID: r.ID, RewardID: g.Reward.ID, Title: g.Reward.Title,
					User: fmt.Sprintf("Kick viewer %d", r.Redeemer.UserID),
				})
			}
		}
		cursor = out.Pagination.NextCursor
		if cursor == "" {
			break
		}
	}
	return all, nil
}

func (c *Client) run(ctx context.Context) {
	c.status(Status{State: "connecting"})
	var users struct {
		Data []struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	name := c.Store.Get().Kick.Username
	if err := c.api(ctx, "GET", "/users", nil, &users); err == nil && len(users.Data) > 0 {
		name = users.Data[0].Name
		_ = c.Store.Update(func(cfg *config.Config) { cfg.Kick.Username = name })
	} else if errors.Is(err, errAuth) {
		c.status(Status{State: "error", Error: err.Error()})
		return
	}

	// Redemptions already waiting when we connect are never run: they may be
	// minutes old and would all hit the treadmill at once.
	var seen map[string]bool
	for {
		list, err := c.pending(ctx)
		if ctx.Err() != nil {
			return
		}
		switch {
		case errors.Is(err, errAuth):
			c.status(Status{State: "error", User: name, Error: err.Error()})
			return
		case err != nil:
			c.status(Status{State: "connecting", User: name, Error: err.Error()})
		default:
			c.status(Status{State: "connected", User: name})
			now := make(map[string]bool, len(list))
			for _, p := range list {
				now[p.ID] = true
				if seen != nil && !seen[p.ID] {
					c.redeem(ctx, p)
				}
			}
			seen = now
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pollInterval):
		}
	}
}

func (c *Client) redeem(ctx context.Context, p pending) {
	matched, ok, _ := c.Handle(p.RewardID, p.Title, p.User)
	if !matched {
		return
	}
	// Accept, or reject to refund the points when the action could not run.
	// Kick only allows this for rewards this app created.
	verb := "reject"
	if ok {
		verb = "accept"
	}
	_ = c.api(ctx, "POST", "/channels/rewards/redemptions/"+verb, map[string]any{"ids": []string{p.ID}}, nil)
}
