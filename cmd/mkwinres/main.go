// Command mkwinres writes rsrc_windows_amd64.syso, the Windows resource
// file the Go linker picks up automatically. It holds the app icon (from
// build/appicon.png) and the same manifest Wails ships: common controls v6
// and per-monitor DPI awareness, so the window is sharp on scaled displays.
//
// Run it from the repository root after changing the icon:
//
//	go run ./cmd/mkwinres
package main

import (
	"image/png"
	"log"
	"os"

	"github.com/tc-hib/winres"
)

func main() {
	f, err := os.Open("build/appicon.png")
	if err != nil {
		log.Fatal(err)
	}
	img, err := png.Decode(f)
	f.Close()
	if err != nil {
		log.Fatal(err)
	}
	icon, err := winres.NewIconFromResizedImage(img, nil) // 256 px down to 16 px
	if err != nil {
		log.Fatal(err)
	}

	rs := winres.ResourceSet{}
	// Wails loads the window icon from resource ID 3 (RT_ICON's number).
	if err := rs.SetIcon(winres.RT_ICON, icon); err != nil {
		log.Fatal(err)
	}
	xml, err := os.ReadFile("build/windows/app.manifest")
	if err != nil {
		log.Fatal(err)
	}
	manifest, err := winres.AppManifestFromXML(xml)
	if err != nil {
		log.Fatal(err)
	}
	rs.SetManifest(manifest)

	out, err := os.Create("rsrc_windows_amd64.syso")
	if err != nil {
		log.Fatal(err)
	}
	defer out.Close()
	if err := rs.WriteObject(out, winres.ArchAMD64); err != nil {
		log.Fatal(err)
	}
	log.Print("wrote rsrc_windows_amd64.syso")
}
