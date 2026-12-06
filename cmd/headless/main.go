// Command headless runs Stream Treadmill without the desktop window: the
// control panel is used from a browser instead. Handy for development and
// for running on machines without WebView2.
package main

import (
	"flag"
	"log"

	"github.com/danotchuuy/stream-treadmill/frontend"
	"github.com/danotchuuy/stream-treadmill/internal/config"
	"github.com/danotchuuy/stream-treadmill/internal/core"
	"github.com/danotchuuy/stream-treadmill/internal/diag"
	"github.com/danotchuuy/stream-treadmill/internal/server"
)

func main() {
	dir := flag.String("config-dir", "", "directory for config.json (default: user config dir)")
	flag.Parse()

	store, err := config.Open(*dir)
	if err != nil {
		log.Fatal(err)
	}
	diag.Init(store.Dir())
	srv := &server.Server{Port: store.Get().Port, Assets: frontend.Dist()}
	app := core.New(store, srv.KickRedirectURI())
	srv.App = app
	l, err := srv.Listen()
	if err != nil {
		log.Fatal(err)
	}
	app.Start()
	defer app.Close()
	log.Printf("control panel: %s   overlay: %s/overlay", srv.BaseURL(), srv.BaseURL())
	log.Fatal(srv.Serve(l))
}
