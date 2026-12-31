package board

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Detect finds board on PATH (no add-on installed) and identifies it.
func TestDetectFindsBoardOnPath(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\nprintf '%s\\n\\n%s\\n' \"board 0.54.0: your Vercel team's message board\" \"usage: board <command>\"\n"
	if err := os.WriteFile(filepath.Join(dir, "board"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	m := New(Options{})
	d := m.Detect(context.Background())
	if d.State != core.Ready {
		t.Fatalf("%+v", d)
	}
}
