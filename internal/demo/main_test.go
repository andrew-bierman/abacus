package demo

import (
	"os"
	"testing"

)

// Tests use an isolated ABACUS_TOOLS_DIR (set by the test harness), so no installed add-on leaks in.
func TestMain(m *testing.M) {
	os.Exit(m.Run())
}
