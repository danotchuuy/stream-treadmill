// Package strava signs in to Strava with OAuth and uploads sessions as
// activities. The user registers their own Strava API application, since
// Strava ties each application to a client secret.
package strava

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/config"
)

// Scope is what the app asks for: creating activities, nothing else.
const Scope = "activity:write"

type Status struct {
	State string `json:"state"` // disconnected, authorizing, connected, error
	User  string `json:"user"`
	Error string `json:"error"`
}

type Client struct {
	Store    *config.Store
	OnStatus func(Status)
	// RedirectURI is where Strava sends the browser back to. Strava allows
	// any localhost address whatever the application's callback domain.
	RedirectURI string
	// Site is "https://www.strava.com" unless a test replaces it.
	Site string
	// PollEvery is the pause between checks on an upload being processed.
	PollEvery time.Duration

	http  http.Client
	mu    sync.Mutex
	state string
}

func (c *Client) site() string {
	if c.Site != "" {
		return c.Site
	}
	return "https://www.strava.com"
}

func (c *Client) status(s Status) {
	if c.OnStatus != nil {
		c.OnStatus(s)
	}
}

// Start reports the saved sign-in, if there is one. It makes no request:
// tokens are refreshed when an upload needs them.
func (c *Client) Start() {
	s := c.Store.Get().Strava
	if s.RefreshToken == "" {
		c.status(Status{State: "disconnected"})
		return
	}
	c.status(Status{State: "connected", User: s.Athlete})
}

// Connected reports whether there is a sign-in to upload with.
func (c *Client) Connected() bool { return c.Store.Get().Strava.RefreshToken != "" }

// Login returns the URL the user must open in a browser to authorise the app.
func (c *Client) Login() (string, error) {
	s := c.Store.Get().Strava
	if s.ClientID == "" || s.ClientSecret == "" {
		return "", errors.New("enter your Strava application's Client ID and Client Secret first")
	}
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	c.mu.Lock()
	c.state = base64.RawURLEncoding.EncodeToString(b)
	state := c.state
	c.mu.Unlock()
	q := url.Values{
		"client_id":       {s.ClientID},
		"redirect_uri":    {c.RedirectURI},
		"response_type":   {"code"},
		"approval_prompt": {"auto"},
		"scope":           {Scope},
		"state":           {state},
	}
	c.status(Status{State: "authorizing"})
	return c.site() + "/oauth/authorize?" + q.Encode(), nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresAt    int64  `json:"expires_at"`
	Athlete      *struct {
		Username  string `json:"username"`
		Firstname string `json:"firstname"`
		Lastname  string `json:"lastname"`
	} `json:"athlete"`
}

func (c *Client) token(ctx context.Context, v url.Values) error {
	s := c.Store.Get().Strava
	v.Set("client_id", s.ClientID)
	v.Set("client_secret", s.ClientSecret)
	req, _ := http.NewRequestWithContext(ctx, "POST", c.site()+"/oauth/token", strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		return fmt.Errorf("Strava refused the sign-in (HTTP %d): %s", res.StatusCode, apiMessage(body))
	}
	var tok tokenResponse
	if err := json.Unmarshal(body, &tok); err != nil || tok.AccessToken == "" {
		return errors.New("Strava returned no access token")
	}
	return c.Store.Update(func(cfg *config.Config) {
		cfg.Strava.AccessToken = tok.AccessToken
		// Strava may hand out a new refresh token, which retires the old one.
		if tok.RefreshToken != "" {
			cfg.Strava.RefreshToken = tok.RefreshToken
		}
		cfg.Strava.Expiry = time.Unix(tok.ExpiresAt, 0)
		if a := tok.Athlete; a != nil {
			name := strings.TrimSpace(a.Firstname + " " + a.Lastname)
			if name == "" {
				name = a.Username
			}
			if name == "" {
				name = "your account"
			}
			cfg.Strava.Athlete = name
		}
	})
}

// Callback completes the sign-in started by Login. scope is what the user
// actually granted, which may be less than was asked for.
func (c *Client) Callback(code, state, scope string) error {
	c.mu.Lock()
	want := c.state
	c.state = ""
	c.mu.Unlock()
	fail := func(err error) error {
		c.status(Status{State: "error", Error: err.Error()})
		return err
	}
	if want == "" || state != want {
		return fail(errors.New("this sign-in link is stale; start again from the app"))
	}
	if !strings.Contains(scope, Scope) {
		return fail(errors.New("the app needs permission to upload activities; leave that box ticked on Strava's page"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := c.token(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {code}}); err != nil {
		return fail(err)
	}
	c.Start()
	return nil
}

// Cancel reports a sign-in the user turned down on Strava's page.
func (c *Client) Cancel() { c.Start() }

// Logout forgets the sign-in and tells Strava to revoke it.
func (c *Client) Logout() {
	s := c.Store.Get().Strava
	_ = c.Store.Update(func(cfg *config.Config) {
		cfg.Strava.AccessToken, cfg.Strava.RefreshToken, cfg.Strava.Athlete = "", "", ""
		cfg.Strava.Expiry = time.Time{}
	})
	c.status(Status{State: "disconnected"})
	if s.RefreshToken == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		v := url.Values{"token": {s.RefreshToken}, "token_type_hint": {"refresh_token"}}
		req, _ := http.NewRequestWithContext(ctx, "POST", c.site()+"/oauth/revoke", strings.NewReader(v.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.SetBasicAuth(s.ClientID, s.ClientSecret)
		if res, err := c.http.Do(req); err == nil {
			res.Body.Close()
		}
	}()
}

// access returns a token good for the next few minutes, refreshing it first
// when needed.
func (c *Client) access(ctx context.Context) (string, error) {
	s := c.Store.Get().Strava
	if s.RefreshToken == "" {
		return "", errors.New("connect Strava first, on the Platforms tab")
	}
	if s.AccessToken == "" || time.Until(s.Expiry) < 5*time.Minute {
		err := c.token(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {s.RefreshToken}})
		if err != nil {
			if ctx.Err() == nil && strings.Contains(err.Error(), "HTTP 4") {
				c.status(Status{State: "error", User: s.Athlete, Error: "Strava no longer accepts the sign-in; disconnect and connect again"})
			}
			return "", err
		}
		s = c.Store.Get().Strava
	}
	return s.AccessToken, nil
}

var tags = regexp.MustCompile(`<[^>]*>`)

// apiMessage pulls the readable part out of a Strava error body.
func apiMessage(body []byte) string {
	var e struct {
		Message string `json:"message"`
		Error   string `json:"error"`
		Errors  []struct {
			Resource, Field, Code string
		} `json:"errors"`
	}
	if json.Unmarshal(body, &e) == nil {
		msg := e.Message
		if msg == "" {
			msg = e.Error
		}
		for _, x := range e.Errors {
			msg += fmt.Sprintf(" (%s %s: %s)", x.Resource, x.Field, x.Code)
		}
		if msg != "" {
			return strings.TrimSpace(tags.ReplaceAllString(msg, ""))
		}
	}
	return strings.TrimSpace(string(body[:min(len(body), 200)]))
}

// Activity is what to upload.
type Activity struct {
	Name, Description string
	// SportType is "Walk" or "Run"; it overrides the sport in the file.
	SportType string
	// ExternalID identifies the upload on Strava's side.
	ExternalID string
	TCX        []byte
}

type upload struct {
	ID         string `json:"id_str"`
	Error      string `json:"error"`
	Status     string `json:"status"`
	ActivityID int64  `json:"activity_id"`
}

// Strava reports a duplicate either as "duplicate of activity 123" or with a
// link to /activities/123.
var duplicate = regexp.MustCompile(`duplicate of .*?(?:activity |activities/)(\d+)`)

// result reads an upload's state: the activity when it is ready, 0 while it
// is still being processed.
func (u *upload) result() (int64, error) {
	if u.ActivityID != 0 {
		return u.ActivityID, nil
	}
	if u.Error == "" {
		return 0, nil
	}
	if m := duplicate.FindStringSubmatch(u.Error); m != nil {
		// Uploaded before, perhaps by hand: that activity is the one.
		id, _ := strconv.ParseInt(m[1], 10, 64)
		return id, nil
	}
	return 0, errors.New("Strava could not use the session: " + strings.TrimSpace(tags.ReplaceAllString(u.Error, "")))
}

func (c *Client) do(req *http.Request, token string) (*upload, error) {
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	var u upload
	parsed := json.Unmarshal(body, &u) == nil
	switch {
	case res.StatusCode == http.StatusTooManyRequests:
		return nil, errors.New("Strava's request limit is used up for now; try again in a quarter of an hour")
	case res.StatusCode >= 300 && parsed && u.Error != "":
		return &u, nil // a refused file; result() explains
	case res.StatusCode >= 300:
		return nil, fmt.Errorf("Strava refused the upload (HTTP %d): %s", res.StatusCode, apiMessage(body))
	case !parsed:
		return nil, errors.New("Strava sent an answer this app does not understand")
	}
	return &u, nil
}

// Upload sends an activity file and waits for Strava to process it. It
// returns the ID of the activity it became.
func (c *Client) Upload(ctx context.Context, a Activity) (int64, error) {
	token, err := c.access(ctx)
	if err != nil {
		return 0, err
	}
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	for k, v := range map[string]string{
		"data_type": "tcx", "name": a.Name, "description": a.Description,
		"trainer": "1", "sport_type": a.SportType, "external_id": a.ExternalID,
	} {
		_ = form.WriteField(k, v)
	}
	part, _ := form.CreateFormFile("file", a.ExternalID+".tcx")
	_, _ = part.Write(a.TCX)
	_ = form.Close()
	req, _ := http.NewRequestWithContext(ctx, "POST", c.site()+"/api/v3/uploads", &buf)
	req.Header.Set("Content-Type", form.FormDataContentType())
	u, err := c.do(req, token)
	if err != nil {
		return 0, err
	}

	every := c.PollEvery
	if every == 0 {
		every = 2 * time.Second
	}
	for tries := 0; ; tries++ {
		if id, err := u.result(); id != 0 || err != nil {
			return id, err
		}
		if u.ID == "" || tries >= 30 {
			return 0, errors.New("Strava is still processing the upload; it should appear there shortly")
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(every):
		}
		req, _ := http.NewRequestWithContext(ctx, "GET", c.site()+"/api/v3/uploads/"+url.PathEscape(u.ID), nil)
		if u, err = c.do(req, token); err != nil {
			return 0, err
		}
	}
}
