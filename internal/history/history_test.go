package history

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUpsertListDeleteAndReload(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)
	old := Session{ID: 1, Start: t0, End: t0.Add(time.Hour), DistanceM: 1609.344, MovingSec: 1800}
	newer := Session{ID: 2, Start: t0.Add(24 * time.Hour), DistanceM: 500}
	for _, x := range []Session{old, newer} {
		if err := s.Upsert(x); err != nil {
			t.Fatal(err)
		}
	}
	// A session in progress is saved repeatedly under the same ID.
	newer.DistanceM = 900
	if err := s.Upsert(newer); err != nil {
		t.Fatal(err)
	}

	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := s.List()
	if len(got) != 2 || got[0].ID != 2 || got[0].DistanceM != 900 || got[1].ID != 1 {
		t.Fatalf("want newest first with the update applied, got %+v", got)
	}

	var buf bytes.Buffer
	if err := s.WriteCSV(&buf); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	// One mile in half an hour is 2 mph.
	if len(lines) != 3 || !strings.Contains(lines[2], ",30.0,1.609,1.000,3.22,2.00,") {
		t.Fatalf("unexpected CSV:\n%s", buf.String())
	}

	if err := s.Delete(2); err != nil {
		t.Fatal(err)
	}
	if got := s.List(); len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("delete: %+v", got)
	}
}

func TestBrokenFileIsSetAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "history.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err == nil {
		t.Fatal("expected an error for an unreadable history")
	}
	if len(s.List()) != 0 {
		t.Fatal("store should start empty")
	}
	if _, err := os.Stat(path + ".broken"); err != nil {
		t.Fatal("the unreadable file should be kept as .broken")
	}
}
