package trackerstore

import (
	"os"
	"testing"

	"github.com/andrew-bierman/abacus/internal/testhome"
)

// Tests run with an isolated HOME and XDG_* dirs (see internal/testhome):
// no test may write into the real ~/.local/share/abacus.
func TestMain(m *testing.M) { os.Exit(testhome.Isolate(m)) }
