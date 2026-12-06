// Package diag is the app's diagnostic log: a timestamped record of what
// the Bluetooth and platform layers did, kept in memory for the control
// panel and appended to diagnostics.log beside the config file.
//
// It never records tokens, secrets or sign-in codes. It does record
// Bluetooth device names and addresses and the signed-in channel names.
package diag

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Version is set at build time with -ldflags "-X .../internal/diag.Version=v1.2.3".
var Version = "dev"

const (
	maxLines    = 3000
	maxFileSize = 2 << 20
)

var (
	mu    sync.Mutex
	lines []string
	file  *os.File
)

// Init starts logging to dir/diagnostics.log and writes the header. Logging
// works without it (memory only), so a failure here is not fatal.
func Init(dir string) {
	path := filepath.Join(dir, "diagnostics.log")
	// Keep one previous log so a crash on the last run is still readable.
	if st, err := os.Stat(path); err == nil && st.Size() > maxFileSize {
		_ = os.Rename(path, path+".old")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	mu.Lock()
	if err == nil {
		file = f
	}
	mu.Unlock()
	Printf("==== Stream Treadmill %s started: %s/%s, %s, %s ====", Version, runtime.GOOS, runtime.GOARCH, osVersion(), runtime.Version())
	if err != nil {
		Printf("diag: no log file: %v", err)
	}
}

// Printf adds one line to the log.
func Printf(format string, args ...any) {
	line := time.Now().Format("2006-01-02 15:04:05.000 ") + strings.ReplaceAll(fmt.Sprintf(format, args...), "\n", " ")
	mu.Lock()
	defer mu.Unlock()
	lines = append(lines, line)
	if len(lines) > maxLines {
		lines = append(lines[:0], lines[len(lines)-maxLines*3/4:]...)
	}
	if file != nil {
		_, _ = file.WriteString(line + "\n")
	}
}

// Text returns the in-memory log, oldest line first.
func Text() string {
	mu.Lock()
	defer mu.Unlock()
	return strings.Join(lines, "\n") + "\n"
}
