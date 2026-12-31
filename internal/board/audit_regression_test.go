package board

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// A post that never started is not "it may have been posted".
func TestAPostThatNeverStartedIsNotAnUnknownOutcome(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "board")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nprintf '%s\\n\\n%s\\n' \"board 0.54.0: your Vercel team's message board\" \"usage: board <command>\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Bin: bin}) // the real runner returns before starting anything
	if d := m.Detect(context.Background()); d.State != core.Ready {
		t.Fatalf("detect = %+v", d)
	}
	ch := core.BoardChange{Op: core.BoardPost, Channel: "general", Text: "hi"}
	argv, err := m.BuildBoardArgv(ch, "abacus-0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = m.RunBoard(ctx, argv, ch); !errors.Is(err, core.ErrNotStarted) || errors.Is(err, core.ErrOutcomeUnknown) {
		t.Fatalf("err = %v", err)
	}
}
