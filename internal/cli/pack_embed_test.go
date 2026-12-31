package cli

import (
	"testing"

	"github.com/andrew-bierman/abacus/internal/packs"
)

// An installed binary runs outside the checkout, where ./packs does not exist
// or belongs to someone else.
func TestBuiltInPacksNeedNoCheckout(t *testing.T) {
	t.Setenv("ABACUS_PACKS_DIR", "")
	t.Chdir(t.TempDir())
	for _, name := range []string{"factory", "github"} {
		if _, err := packs.Load(packRoot(), name); err != nil {
			t.Errorf("Load(%q): %v", name, err)
		}
	}
}
