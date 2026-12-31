package tui

import (
	"os"
	"path/filepath"
	"testing"
)

// These tests describe a development build (no tools built in) unless a test sets up a fake tool
// set itself, so they pass under -tags embedtools too, where the real blobs would otherwise be seen.
func TestMain(m *testing.M) {
	os.Setenv("ABACUS_TOOLS_DIR", filepath.Join(os.TempDir(), "abacus-tui-test-tools"))
	answerAfter = 0 // keys in these tests come without a pause; answer_test.go sets it
	os.Exit(m.Run())
}
