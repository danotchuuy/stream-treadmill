// Command mkwinres writes rsrc_windows_amd64.syso, the Windows resource
// file the Go linker picks up automatically. It holds the app icon (from
// build/appicon.png) and the same manifest Wails ships: common controls v6
// and per-monitor DPI awareness, so the window is sharp on scaled displays.
// It also writes build/windows/icon.ico for the notification area icon.
//
// Run it from the repository root after changing the icon:
//
//	go run ./cmd/mkwinres
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"log"
	"os"

	"github.com/tc-hib/winres"
	"golang.org/x/image/draw"
)

// bmpICO builds an .ico holding img at the given sizes as uncompressed
// 32-bit bitmaps, the form every Windows icon loader understands at small
// sizes (PNG-compressed entries are only guaranteed to work at 256 px).
func bmpICO(img image.Image, sizes ...int) []byte {
	le := binary.LittleEndian
	var dir, data bytes.Buffer
	_ = binary.Write(&dir, le, []uint16{0, 1, uint16(len(sizes))})
	offset := 6 + 16*len(sizes)
	for _, n := range sizes {
		small := image.NewNRGBA(image.Rect(0, 0, n, n))
		draw.CatmullRom.Scale(small, small.Bounds(), img, img.Bounds(), draw.Src, nil)
		var b bytes.Buffer
		// BITMAPINFOHEADER; the height covers the colour rows plus the mask.
		_ = binary.Write(&b, le, struct {
			Size          uint32
			Width, Height int32
			Planes, Bits  uint16
			Rest          [6]uint32
		}{Size: 40, Width: int32(n), Height: int32(2 * n), Planes: 1, Bits: 32})
		for y := n - 1; y >= 0; y-- { // bottom-up BGRA
			for x := 0; x < n; x++ {
				c := small.NRGBAAt(x, y)
				b.Write([]byte{c.B, c.G, c.R, c.A})
			}
		}
		// The 1-bit mask, rows padded to 32 bits; alpha does the real work.
		b.Write(make([]byte, (n+31)/32*4*n))
		dir.Write([]byte{byte(n), byte(n), 0, 0})
		_ = binary.Write(&dir, le, []uint16{1, 32})
		_ = binary.Write(&dir, le, []uint32{uint32(b.Len()), uint32(offset)})
		offset += b.Len()
		data.Write(b.Bytes())
	}
	return append(dir.Bytes(), data.Bytes()...)
}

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

	// The notification area icon is loaded from a plain .ico embedded in the app.
	if err := os.WriteFile("build/windows/icon.ico", bmpICO(img, 16, 24, 32, 48, 64), 0o644); err != nil {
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
