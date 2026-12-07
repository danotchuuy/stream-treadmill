package main

import (
	_ "embed"
	"runtime"
	"sync/atomic"

	"fyne.io/systray"
)

//go:embed build/windows/icon.ico
var trayIcon []byte

var trayUp atomic.Bool

// startTray puts the app's icon in the notification area: a click opens the
// window, and the menu offers Open and Quit. It runs its own message loop on
// its own thread, alongside the window's.
func startTray(open, quit func()) {
	go func() {
		runtime.LockOSThread()
		systray.Run(func() {
			systray.SetIcon(trayIcon)
			systray.SetTooltip("Stream Treadmill")
			systray.SetOnTapped(open)
			mOpen := systray.AddMenuItem("Open Stream Treadmill", "Show the window")
			mQuit := systray.AddMenuItem("Quit", "Close Stream Treadmill")
			trayUp.Store(true)
			for {
				select {
				case <-mOpen.ClickedCh:
					open()
				case <-mQuit.ClickedCh:
					quit()
				}
			}
		}, nil)
	}()
}

// trayReady reports whether the icon is showing. The window is only ever
// hidden when it is, so there is always a way back to it.
func trayReady() bool { return trayUp.Load() }

func stopTray() {
	if trayUp.Swap(false) {
		systray.Quit()
	}
}
