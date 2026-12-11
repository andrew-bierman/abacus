package core_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/embedtools/embedtest"
)

// embeddedIn installs a fake embedded set and an extraction root under a temp dir.
func embeddedIn(t *testing.T) (set *embedtest.Set, root string) {
	t.Helper()
	set = embedtest.Standard()
	t.Cleanup(core.SetEmbeddedForTest(set.FS))
	root = filepath.Join(t.TempDir(), "tools")
	t.Setenv(core.ToolsDirEnv, root)
	return set, root
}

func mustReadDir(t *testing.T, d string) []string {
	t.Helper()
	es, err := os.ReadDir(d)
	if err != nil {
		t.Fatal(err)
	}
	var n []string
	for _, e := range es {
		n = append(n, e.Name())
	}
	return n
}

func TestAManifestCannotNameAPathOutsideTheCache(t *testing.T) {
	for _, name := range []string{"../evil", "a/b", "/abs", "", "BD", "bd\x00"} {
		set := embedtest.Standard()
		set.Manifest.Tools[0].Name = name
		set.Write()
		restore := core.SetEmbeddedForTest(set.FS)
		_, why := core.ResolveEmbedded("bd")
		restore()
		if why == "" {
			t.Errorf("name %q was accepted", name)
		}
	}
}
