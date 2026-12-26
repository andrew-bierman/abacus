package board

import (
	"context"
	"errors"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// A post that never started is not "it may have been posted".
func TestAPostThatNeverStartedIsNotAnUnknownOutcome(t *testing.T) {
	m := New(Options{Bin: "/nonexistent/board"}) // the real runner returns before starting anything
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
