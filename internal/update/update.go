// Package update checks GitHub releases for a newer build and, when the
// user asks for it, replaces the running executable and restarts.
//
// Nothing is installed without an explicit request. A download is accepted
// only if it matches the size and SHA-256 digest GitHub publishes for the
// release asset. The builds are not code-signed, so trust rests on the
// GitHub repository itself.
package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danotchuuy/stream-treadmill/internal/diag"
)

const (
	// Repo is where releases are published.
	Repo      = "danotchuuy/stream-treadmill"
	assetName = "StreamTreadmill.exe"
	// AfterUpdateFlag is passed to the restarted app so it waits for the old
	// process to release the local port instead of failing straight away.
	AfterUpdateFlag = "-after-update"
)

// Status is what the control panel shows.
type Status struct {
	Current string `json:"current"`
	Latest  string `json:"latest"`
	// Available is true when Latest is newer than Current.
	Available bool   `json:"available"`
	Notes     string `json:"notes"`
	PageURL   string `json:"pageUrl"`
	// State is idle, checking, downloading, restarting or error.
	State    string    `json:"state"`
	Progress float64   `json:"progress"` // 0..1 while downloading
	Error    string    `json:"error"`
	Checked  time.Time `json:"checked"`
	// CanInstall is false for development builds and non-Windows hosts.
	CanInstall bool `json:"canInstall"`
}

type asset struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"` // "sha256:<hex>"
	URL    string `json:"browser_download_url"`
}

type release struct {
	Tag     string  `json:"tag_name"`
	Draft   bool    `json:"draft"`
	Body    string  `json:"body"`
	HTMLURL string  `json:"html_url"`
	Assets  []asset `json:"assets"`
}

// Manager tracks update state for one running app.
type Manager struct {
	// Current is the running version, e.g. "v0.1.5". Anything that is not a
	// release version (such as "dev") never offers an install.
	Current string
	// Quit shuts the app down cleanly after the new build has been started.
	Quit func()
	// API is the GitHub API base; overridden in tests.
	API string

	http   http.Client
	mu     sync.Mutex
	st     Status
	latest *release
	busy   bool
}

func (m *Manager) api() string {
	if m.API != "" {
		return m.API
	}
	return "https://api.github.com"
}

// Status returns the current state.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.st
	s.Current = m.Current
	if s.State == "" {
		s.State = "idle"
	}
	_, isRelease := parseVersion(m.Current)
	s.CanInstall = isRelease && runtime.GOOS == "windows"
	return s
}

func (m *Manager) set(fn func(*Status)) {
	m.mu.Lock()
	fn(&m.st)
	m.mu.Unlock()
}

// parseVersion reads "v1.2.3" (the leading v is optional).
func parseVersion(s string) ([3]int, bool) {
	var v [3]int
	parts := strings.Split(strings.TrimPrefix(s, "v"), ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

func newer(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

func (r *release) asset() *asset {
	for i := range r.Assets {
		if r.Assets[i].Name == assetName {
			return &r.Assets[i]
		}
	}
	return nil
}

// Check asks GitHub for the newest release that carries the Windows build.
func (m *Manager) Check(ctx context.Context) error {
	m.mu.Lock()
	if m.busy {
		m.mu.Unlock()
		return errors.New("an update is already in progress")
	}
	m.st.State, m.st.Error = "checking", ""
	m.mu.Unlock()

	best, err := m.fetchLatest(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st.Checked = time.Now()
	if err != nil {
		diag.Printf("update: check failed: %v", err)
		m.st.State, m.st.Error = "error", "Could not check for updates: "+err.Error()
		return err
	}
	m.st.State = "idle"
	m.latest = best
	m.st.Latest, m.st.Notes, m.st.PageURL, m.st.Available = "", "", "", false
	if best != nil {
		cur, isRelease := parseVersion(m.Current)
		latest, _ := parseVersion(best.Tag)
		m.st.Latest, m.st.Notes, m.st.PageURL = best.Tag, best.Body, best.HTMLURL
		m.st.Available = !isRelease || newer(latest, cur)
	}
	diag.Printf("update: current %s, latest %s, available=%v", m.Current, m.st.Latest, m.st.Available)
	return nil
}

func (m *Manager) fetchLatest(ctx context.Context) (*release, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", m.api()+"/repos/"+Repo+"/releases?per_page=30", nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "StreamTreadmill-updater")
	res, err := m.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub answered %s", res.Status)
	}
	var list []release
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&list); err != nil {
		return nil, err
	}
	var best *release
	var bestV [3]int
	for i := range list {
		r := &list[i]
		v, ok := parseVersion(r.Tag)
		if r.Draft || !ok || r.asset() == nil {
			continue
		}
		if best == nil || newer(v, bestV) {
			best, bestV = r, v
		}
	}
	return best, nil
}

// Install downloads the latest release, swaps it in for the running
// executable, starts it and asks the app to quit. It returns once the
// download has started; progress and failures show up in Status.
func (m *Manager) Install() error {
	st := m.Status()
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.busy:
		return errors.New("an update is already in progress")
	case !st.CanInstall:
		return errors.New("this build cannot update itself; download the new version from the releases page")
	case m.latest == nil || !m.st.Available:
		return errors.New("no update is available")
	}
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return err
	}
	rel := m.latest
	m.busy = true
	m.st.State, m.st.Error, m.st.Progress = "downloading", "", 0

	go func() {
		err := m.replace(context.Background(), rel, exe)
		if err == nil {
			err = startDetached(exe)
		}
		if err != nil {
			diag.Printf("update: install of %s failed: %v", rel.Tag, err)
			m.mu.Lock()
			m.busy = false
			m.st.State, m.st.Error = "error", "The update could not be installed: "+err.Error()
			m.mu.Unlock()
			return
		}
		diag.Printf("update: %s installed, restarting", rel.Tag)
		m.set(func(s *Status) { s.State = "restarting" })
		time.Sleep(500 * time.Millisecond) // let the panel show "restarting"
		if m.Quit != nil {
			m.Quit()
		}
	}()
	return nil
}

// replace downloads rel's build, verifies it and puts it at exe. The old
// executable is kept as exe+".old" (a running .exe can be renamed but not
// overwritten on Windows) and removed by Cleanup on the next start.
func (m *Manager) replace(ctx context.Context, rel *release, exe string) error {
	a := rel.asset()
	want, ok := strings.CutPrefix(a.Digest, "sha256:")
	if !ok || len(want) != 64 {
		return errors.New("the release has no SHA-256 digest to verify the download against")
	}
	diag.Printf("update: downloading %s (%d bytes)", rel.Tag, a.Size)

	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", a.URL, nil)
	req.Header.Set("User-Agent", "StreamTreadmill-updater")
	res, err := m.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("download answered %s", res.Status)
	}

	tmp := exe + ".new"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return fmt.Errorf("cannot write next to the app (%w); move it to a folder you can write to", err)
	}
	keep := false
	defer func() {
		f.Close()
		if !keep {
			os.Remove(tmp)
		}
	}()

	h := sha256.New()
	var done int64
	buf := make([]byte, 256<<10)
	// One byte past the expected size is enough to detect an oversized file.
	body := io.LimitReader(res.Body, a.Size+1)
	for {
		n, rerr := body.Read(buf)
		if n > 0 {
			if _, err := f.Write(buf[:n]); err != nil {
				return err
			}
			h.Write(buf[:n])
			done += int64(n)
			if a.Size > 0 {
				p := float64(done) / float64(a.Size)
				m.set(func(s *Status) { s.Progress = min(p, 1) })
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); done != a.Size || got != want {
		return fmt.Errorf("the download does not match the published release (got %d bytes, sha256 %s)", done, got)
	}

	old := exe + ".old"
	os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		return err
	}
	if err := os.Rename(tmp, exe); err != nil {
		_ = os.Rename(old, exe) // put the working build back
		return err
	}
	keep = true
	return nil
}

func startDetached(exe string) error {
	cmd := exec.Command(exe, AfterUpdateFlag)
	cmd.Dir = filepath.Dir(exe)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// Cleanup removes the previous build left behind by an update.
func Cleanup() {
	if exe, err := os.Executable(); err == nil {
		if exe, err = filepath.EvalSymlinks(exe); err == nil {
			os.Remove(exe + ".old")
			os.Remove(exe + ".new")
		}
	}
}

// Run checks at start-up and then every six hours.
func (m *Manager) Run() {
	for {
		_ = m.Check(context.Background())
		time.Sleep(6 * time.Hour)
	}
}
