package tui

import (
	"os"
	"testing"

	"github.com/andrew-bierman/abacus/internal/testhome"
)

// These tests describe a development build (no tools built in) unless a test sets up a fake tool
// set itself, so they pass under -tags embedtools too, where the real blobs would otherwise be seen.
func TestMain(m *testing.M) {
	answerAfter = 0 // keys in these tests come without a pause; answer_test.go sets it
	// Isolated HOME/XDG_* (see internal/testhome): no test writes into the
	// real ~/.local/share/abacus.
	os.Exit(testhome.Isolate(m))
}
