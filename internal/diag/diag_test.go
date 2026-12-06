package diag

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLogKeepsRecentLinesAndWritesFile(t *testing.T) {
	dir := t.TempDir()
	Init(dir)
	for i := 0; i < maxLines+500; i++ {
		Printf("line %d\nsecond half", i)
	}
	text := Text()
	if n := strings.Count(text, "\n"); n > maxLines {
		t.Fatalf("kept %d lines, cap is %d", n, maxLines)
	}
	if !strings.Contains(text, "line 3499 second half") || strings.Contains(text, "line 0 ") {
		t.Fatal("expected newest lines kept, oldest dropped, newlines flattened")
	}
	b, err := os.ReadFile(filepath.Join(dir, "diagnostics.log"))
	if err != nil || !strings.Contains(string(b), "started") || !strings.Contains(string(b), "line 0 ") {
		t.Fatalf("log file incomplete: %v", err)
	}
}
