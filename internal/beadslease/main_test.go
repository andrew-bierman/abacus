package beadslease

import (
	"os"
	"testing"

	"github.com/andrew-bierman/abacus/internal/testhome"
)

// Tests use an isolated ABACUS_TOOLS_DIR (set by the test harness), so no installed add-on leaks in.
// Tests run with an isolated HOME and XDG_* dirs (see internal/testhome),
// so no test writes into the real ~/.local/share/abacus.
func TestMain(m *testing.M) { os.Exit(testhome.Isolate(m)) }
