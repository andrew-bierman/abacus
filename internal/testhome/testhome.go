// Package testhome isolates every test process from the real user's data
// dir. XDG_DATA_HOME overrides HOME, so setting only HOME (or only
// ABACUS_TOOLS_DIR) still leaks: a test that installs an add-on writes
// ~/.local/share/abacus/tools/addons/<name> on the real machine. Isolate
// sets HOME and every XDG_* dir plus ABACUS_TOOLS_DIR under one fresh temp
// root, so no test can touch ~/.local/share, ~/.abacus or ~/.config.
package testhome

import (
	"fmt"
	"go/build"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// clearLeakyEnv drops caller-set ABACUS_HOME, ABACUS_BD_DIR and every
// ABACUS_*_BIN override: any of them can point at the real user's home
// and defeat the isolated HOME/XDG_* dirs below.
func clearLeakyEnv() {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if k == "ABACUS_HOME" || k == "ABACUS_BD_DIR" || (strings.HasPrefix(k, "ABACUS_") && strings.HasSuffix(k, "_BIN")) {
			_ = os.Unsetenv(k)
		}
	}
}

// keepGoCaches pins Go's build and module caches to where they are now. Their defaults are under HOME,
// so a `go build` started by a test would otherwise compile the standard library and fetch every module
// again into the temp root, and leave it behind: module files are read-only, so it could not be removed.
func keepGoCaches() {
	if dir, err := os.UserCacheDir(); err == nil && os.Getenv("GOCACHE") == "" {
		_ = os.Setenv("GOCACHE", filepath.Join(dir, "go-build"))
	}
	if paths := filepath.SplitList(build.Default.GOPATH); len(paths) > 0 && os.Getenv("GOMODCACHE") == "" {
		_ = os.Setenv("GOMODCACHE", filepath.Join(paths[0], "pkg", "mod"))
	}
}

// Isolate points HOME, all XDG_* dirs and ABACUS_TOOLS_DIR at a fresh temp
// root for the whole test process. Call it from TestMain before m.Run.
func Isolate(m *testing.M) int {
	// Code under test starts adapters as "<this program> adapter NAME". In a test that
	// program is the test binary, which would run the whole suite again, recursively.
	if isAdapterReexec(os.Args) {
		fmt.Fprintln(os.Stderr, "testhome: a test binary cannot serve as an adapter")
		return 2
	}
	dropRealTools()
	root, err := os.MkdirTemp("", "abacus-test-home-*")
	if err != nil {
		panic("testhome: " + err.Error())
	}
	clearLeakyEnv()
	keepGoCaches()
	_ = os.Setenv("HOME", root)
	_ = os.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	_ = os.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	_ = os.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	_ = os.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
	_ = os.Setenv("ABACUS_TOOLS_DIR", filepath.Join(root, "tools"))
	_ = os.Setenv("TMPDIR", filepath.Join(root, "tmp"))
	_ = os.MkdirAll(filepath.Join(root, "tmp"), 0o755)
	code := m.Run()
	_ = os.RemoveAll(root)
	return code
}

// AssertIsolated fails the test if the process is not running under
// Isolate: HOME and every XDG_* dir must be set, absolute, and inside one
// temp root, and ABACUS_TOOLS_DIR must be under HOME. This is the guard
// against a package forgetting its TestMain.
func AssertIsolated(t *testing.T) {
	t.Helper()
	home := os.Getenv("HOME")
	if home == "" || !filepath.IsAbs(home) {
		t.Fatalf("HOME is not an isolated absolute path: %q", home)
	}
	for _, k := range []string{"XDG_DATA_HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		v := os.Getenv(k)
		if v == "" || !filepath.IsAbs(v) {
			t.Fatalf("%s is not an isolated absolute path: %q", k, v)
		}
		if !strings.HasPrefix(v, home+string(os.PathSeparator)) {
			t.Fatalf("%s %q is not under HOME %q", k, v, home)
		}
	}
	tools := os.Getenv("ABACUS_TOOLS_DIR")
	if tools == "" || !filepath.IsAbs(tools) || !strings.HasPrefix(tools, home+string(os.PathSeparator)) {
		t.Fatalf("ABACUS_TOOLS_DIR %q is not under HOME %q", tools, home)
	}
	if v := os.Getenv("ABACUS_HOME"); v != "" {
		t.Fatalf("ABACUS_HOME %q was not cleared by Isolate", v)
	}
	if v := os.Getenv("ABACUS_BD_DIR"); v != "" {
		t.Fatalf("ABACUS_BD_DIR %q was not cleared by Isolate", v)
	}
	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "ABACUS_") && strings.HasSuffix(k, "_BIN") && v != "" {
			t.Fatalf("%s %q was not cleared by Isolate", k, v)
		}
	}
}

func isAdapterReexec(args []string) bool { return len(args) > 1 && args[1] == "adapter" }

// dropRealTools removes PATH folders holding a real lambe, so no test can read or write
// the developer's live factory.
func dropRealTools() {
	var keep []string
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if _, err := os.Stat(filepath.Join(dir, "lambe")); err != nil {
			keep = append(keep, dir)
		}
	}
	_ = os.Setenv("PATH", strings.Join(keep, string(os.PathListSeparator)))
}
