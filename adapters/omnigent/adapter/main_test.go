package omnigent

import (
	"go/build"
	"os"
	"path/filepath"
	"testing"
)

// TestMain isolates HOME/XDG_* so no adapter test can touch the real
// ~/.local/share/abacus. Stdlib only: the arch test forbids abacus imports
// in this package, including in tests.
func TestMain(m *testing.M) {
	root, err := os.MkdirTemp("", "abacus-omnigent-adapter-test-*")
	if err != nil {
		panic(err)
	}
	// Go's caches default to a place under HOME: pinned first, or every `go build` here starts cold.
	if dir, err := os.UserCacheDir(); err == nil && os.Getenv("GOCACHE") == "" {
		_ = os.Setenv("GOCACHE", filepath.Join(dir, "go-build"))
	}
	if paths := filepath.SplitList(build.Default.GOPATH); len(paths) > 0 && os.Getenv("GOMODCACHE") == "" {
		_ = os.Setenv("GOMODCACHE", filepath.Join(paths[0], "pkg", "mod"))
	}
	_ = os.Setenv("HOME", root)
	_ = os.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	_ = os.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	_ = os.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	_ = os.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
	_ = os.Setenv("ABACUS_TOOLS_DIR", filepath.Join(root, "tools"))
	for _, k := range []string{"OMNIGENT_SERVER_URL", "OMNIGENT_BIN", "OMNIGENT_DATA_DIR", "OMNIGENT_CONFIG_HOME"} {
		_ = os.Unsetenv(k)
	}
	code := m.Run()
	_ = os.RemoveAll(root)
	os.Exit(code)
}
