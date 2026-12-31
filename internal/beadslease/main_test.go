package beadslease

import (
	"os"
	"path/filepath"
	"testing"
)

// Tests use an isolated ABACUS_TOOLS_DIR (set by the test harness), so no installed add-on leaks in.
func TestMain(m *testing.M) {
	os.Setenv("ABACUS_TOOLS_DIR", filepath.Join(os.TempDir(), "abacus-test-tools-"+filepath.Base(os.Args[0])))
	os.Exit(m.Run())
}
