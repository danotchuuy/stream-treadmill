// Stream Treadmill desktop app: a Wails window around the control panel,
// plus the local server that OBS loads the overlay from.
package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/danotchuuy/stream-treadmill/frontend"
	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/core"
	"github.com/danotchuuy/stream-treadmill/internal/diag"
	"github.com/danotchuuy/stream-treadmill/internal/hotkey"
	"github.com/danotchuuy/stream-treadmill/internal/server"
	"github.com/danotchuuy/stream-treadmill/internal/update"
)

func fatal(msg string) {
	_ = wails.Run(&options.App{
		Title: "Stream Treadmill", Width: 480, Height: 200,
		AssetServer: &assetserver.Options{Handler: http.NotFoundHandler()},
		OnStartup: func(ctx context.Context) {
			_, _ = runtime.MessageDialog(ctx, runtime.MessageDialogOptions{
				Type: runtime.ErrorDialog, Title: "Stream Treadmill could not start", Message: msg,
			})
			runtime.Quit(ctx)
		},
	})
}

// showRunningInstance asks an already-running copy of the app to show its
// window, and reports whether one answered.
func showRunningInstance(base string) bool {
	client := http.Client{Timeout: 3 * time.Second}
	res, err := client.Post(base+"/api/window/show", "application/json", strings.NewReader("{}"))
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == http.StatusOK
}

func main() {
	store, err := config.Open("")
	if err != nil {
		fatal("Could not read the settings file: " + err.Error())
		return
	}
	diag.Init(store.Dir())
	srv := &server.Server{Port: store.Get().Port, Assets: frontend.Dist()}
	app := core.New(store, srv.KickRedirectURI())
	srv.App = app
	update.Cleanup()
	wait := time.Duration(0)
	if slices.Contains(os.Args[1:], update.AfterUpdateFlag) {
		wait = 20 * time.Second // the previous build is still shutting down
	}
	l, err := srv.ListenRetry(wait)
	if err != nil && wait == 0 && showRunningInstance(srv.BaseURL()) {
		return // already running, perhaps hidden in the tray; its window is up now
	}
	if err != nil {
		fatal("Could not open the local port (is Stream Treadmill already running?): " + err.Error())
		return
	}
	var window atomic.Pointer[context.Context]
	var quitting atomic.Bool
	quit := func() {
		quitting.Store(true) // a real exit, not a close-to-tray
		if ctx := window.Load(); ctx != nil {
			runtime.Quit(*ctx) // runs OnShutdown, then the process exits
		} else {
			os.Exit(0)
		}
	}
	show := func() {
		if ctx := window.Load(); ctx != nil {
			runtime.WindowShow(*ctx)
			runtime.WindowUnminimise(*ctx)
		}
	}
	srv.Update = &update.Manager{Current: diag.Version, Quit: quit}
	srv.OnShow = show
	srv.Hotkeys = &hotkey.Manager{Handle: func(cmd string) {
		if err := app.RunCommand(cmd); err != nil {
			diag.Printf("hotkey: %s: %v", cmd, err)
		}
	}}
	srv.ApplyHotkeys()
	go srv.Update.Run()
	go func() { _ = srv.Serve(l) }()
	app.Start()

	// The window's pages come from Wails' own asset server, which cannot
	// stream, so they call the local server directly; this tells them where.
	bootstrap := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/bootstrap.json" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"apiBase": srv.BaseURL()})
	})

	err = wails.Run(&options.App{
		Title:     "Stream Treadmill",
		Width:     1080,
		Height:    760,
		MinWidth:  760,
		MinHeight: 560,
		AssetServer: &assetserver.Options{
			Assets:  frontend.Dist(),
			Handler: bootstrap,
		},
		OnStartup: func(ctx context.Context) {
			window.Store(&ctx)
			startTray(show, quit)
		},
		// With "keep running in the tray" on, closing the window hides it.
		OnBeforeClose: func(ctx context.Context) bool {
			if quitting.Load() || !store.Get().CloseToTray || !trayReady() {
				return false
			}
			runtime.WindowHide(ctx)
			return true
		},
		OnShutdown: func(context.Context) {
			app.Close()
			stopTray()
		},
	})
	if err != nil {
		println("Error:", err.Error())
	}
}
