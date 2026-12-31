package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMain(m *testing.M) {
	os.Setenv("ABACUS_TOOLS_DIR", filepath.Join(os.TempDir(), "abacus-test-tools-"+filepath.Base(os.Args[0])))
	os.Exit(m.Run())
}
