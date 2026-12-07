//go:build !windows

package main

// The notification area icon is Windows-only.
func startTray(open, quit func()) {}

func trayReady() bool { return false }

func stopTray() {}
