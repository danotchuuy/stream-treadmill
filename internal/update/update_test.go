package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersions(t *testing.T) {
	a, ok := parseVersion("v0.10.2")
	b, _ := parseVersion("0.9.12")
	if !ok || !newer(a, b) || newer(b, a) || newer(a, a) {
		t.Fatal("version ordering is wrong")
	}
	for _, bad := range []string{"dev", "v1.2", "v1.2.x", ""} {
		if _, ok := parseVersion(bad); ok {
			t.Fatalf("%q parsed as a version", bad)
		}
	}
}

func server(t *testing.T, build []byte, digest string) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/download") {
			w.Write(build)
			return
		}
		exe := asset{Name: assetName, Size: int64(len(build)), Digest: digest, URL: srv.URL + "/download"}
		json.NewEncoder(w).Encode([]release{
			{Tag: "v0.2.0", Assets: []asset{exe}, Body: "notes"},
			{Tag: "v0.9.0", Draft: true, Assets: []asset{exe}},
			{Tag: "v0.3.0"}, // no Windows build attached
			{Tag: "nightly", Assets: []asset{exe}},
			{Tag: "v0.1.9", Assets: []asset{exe}},
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func digestOf(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func TestCheckPicksNewestUsableRelease(t *testing.T) {
	build := []byte("MZ new build")
	srv := server(t, build, digestOf(build))

	m := &Manager{Current: "v0.1.5", API: srv.URL}
	if err := m.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s := m.Status(); s.Latest != "v0.2.0" || !s.Available || s.Notes != "notes" {
		t.Fatalf("%+v", s)
	}
	m = &Manager{Current: "v0.2.0", API: srv.URL}
	_ = m.Check(context.Background())
	if s := m.Status(); s.Available {
		t.Fatalf("offered an update to the same version: %+v", s)
	}
}

func TestReplaceVerifiesAndSwaps(t *testing.T) {
	build := []byte("MZ new build")
	exe := filepath.Join(t.TempDir(), "app.exe")
	write := func() { os.WriteFile(exe, []byte("old build"), 0o755) }
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }

	// A download that does not match the published digest is rejected and
	// the running build is left untouched.
	write()
	bad := server(t, build, digestOf([]byte("something else")))
	m := &Manager{Current: "v0.1.5", API: bad.URL}
	_ = m.Check(context.Background())
	if err := m.replace(context.Background(), m.latest, exe); err == nil {
		t.Fatal("accepted a download with the wrong digest")
	}
	if read(exe) != "old build" {
		t.Fatal("running build was modified by a rejected update")
	}
	if _, err := os.Stat(exe + ".new"); err == nil {
		t.Fatal("rejected download left behind")
	}

	// A release without a digest cannot be verified, so it is refused.
	none := server(t, build, "")
	m = &Manager{Current: "v0.1.5", API: none.URL}
	_ = m.Check(context.Background())
	if err := m.replace(context.Background(), m.latest, exe); err == nil {
		t.Fatal("accepted a download with no digest")
	}

	good := server(t, build, digestOf(build))
	m = &Manager{Current: "v0.1.5", API: good.URL}
	_ = m.Check(context.Background())
	if err := m.replace(context.Background(), m.latest, exe); err != nil {
		t.Fatal(err)
	}
	if read(exe) != string(build) || read(exe+".old") != "old build" {
		t.Fatalf("swap wrong: exe=%q old=%q", read(exe), read(exe+".old"))
	}
}

func TestDevBuildNeverInstalls(t *testing.T) {
	build := []byte("MZ")
	srv := server(t, build, digestOf(build))
	m := &Manager{Current: "dev", API: srv.URL}
	_ = m.Check(context.Background())
	if s := m.Status(); s.CanInstall {
		t.Fatalf("%+v", s)
	}
	if err := m.Install(); err == nil {
		t.Fatal("dev build agreed to replace itself")
	}
}
