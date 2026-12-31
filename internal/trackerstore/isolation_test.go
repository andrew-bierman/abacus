package trackerstore

import (
	"testing"

	"github.com/andrew-bierman/abacus/internal/testhome"
)

// The real user's data dir must never be used: TestMain isolates HOME and
// every XDG_* dir, and this fails if that isolation is lost.
func TestTestHomeIsolated(t *testing.T) { testhome.AssertIsolated(t) }
