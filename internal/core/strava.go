package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/diag"
	"github.com/danotchuuy/stream-treadmill/internal/history"
	"github.com/danotchuuy/stream-treadmill/internal/strava"
)

// UploadSession sends a finished session to Strava and returns the activity
// it became. A session uploaded before returns that activity again.
func (a *App) UploadSession(ctx context.Context, id int64) (int64, error) {
	a.uploadMu.Lock()
	defer a.uploadMu.Unlock()
	x, found := a.History.Get(id)
	switch {
	case !found:
		return 0, errors.New("session not found")
	case x.StravaID != 0:
		return x.StravaID, nil
	case id == a.Snapshot().SessionID:
		return 0, errors.New("this session is still going; press Reset session on the Dashboard to finish it first")
	}
	cfg := a.Store.Get()
	sport, name := cfg.Strava.SportType, "Treadmill walk"
	if sport == "Run" {
		name = "Treadmill run"
	} else {
		sport = "Walk"
	}
	var tcx bytes.Buffer
	if err := history.WriteTCX(&tcx, x, a.History.Series(id)); err != nil {
		return 0, err
	}
	activity, err := a.Strava.Upload(ctx, strava.Activity{
		Name: name, Description: "Recorded with Stream Treadmill.", SportType: sport,
		ExternalID: fmt.Sprintf("stream-treadmill-%d", id), TCX: tcx.Bytes(),
	})
	e := LogEntry{Platform: "strava", User: "you", Action: "Upload session of " + x.Start.Local().Format("2 Jan 15:04"), OK: err == nil, Message: "uploaded"}
	if err != nil {
		e.Message = err.Error()
	} else if err = a.History.SetStrava(id, activity); err != nil {
		e.OK, e.Message = false, "uploaded, but could not note it in the history: "+err.Error()
	}
	a.update(func(*State) { a.logLocked(e) })
	return activity, err
}

// autoWindow is how far back automatic uploads look for sessions that have
// not been sent, such as one that ended when the app was closed.
const autoWindow = 7 * 24 * time.Hour

// autoUpload sends the finished sessions that are due, when automatic
// uploads are on. It gives up at the first failure until next time.
func (a *App) autoUpload() {
	cfg := a.Store.Get().Strava
	if !cfg.AutoUpload || !a.Strava.Connected() || a.History == nil {
		return
	}
	current := a.Snapshot().SessionID
	list := a.History.List()
	for i := len(list) - 1; i >= 0; i-- { // oldest first
		x := list[i]
		if x.Simulated || x.StravaID != 0 || x.ID == current || x.Start.Before(cfg.AutoSince) || time.Since(x.Start) > autoWindow {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		_, err := a.UploadSession(ctx, x.ID)
		cancel()
		if err != nil {
			diag.Printf("strava: automatic upload stopped: %v", err)
			return
		}
	}
}
