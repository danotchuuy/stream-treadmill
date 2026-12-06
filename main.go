// Stream Treadmill desktop app: a Wails window around the control panel,
// plus the local server that OBS loads the overlay from.
package main

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/danotchuuy/stream-treadmill/frontend"
	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/core"
	"github.com/danotchuuy/stream-treadmill/internal/diag"
	"github.com/danotchuuy/stream-treadmill/internal/server"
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
	l, err := srv.Listen()
	if err != nil {
		fatal("Could not open the local port (is Stream Treadmill already running?): " + err.Error())
		return
	}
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
		OnShutdown: func(context.Context) { app.Close() },
	})
	if err != nil {
		println("Error:", err.Error())
	}
}
