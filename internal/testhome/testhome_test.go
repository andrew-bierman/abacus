package testhome_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/testhome"
)

func TestMain(m *testing.M) { os.Exit(testhome.Isolate(m)) }

func TestIsolated(t *testing.T) {
	testhome.AssertIsolated(t)
	// The data dir a test resolves must be the isolated one, never the
	// real ~/.local/share/abacus.
	d, err := core.DefaultDataDir()
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.HasPrefix(d, os.Getenv("XDG_DATA_HOME")+string(os.PathSeparator)) {
		t.Fatalf("DefaultDataDir %q is not under XDG_DATA_HOME %q", d, os.Getenv("XDG_DATA_HOME"))
	}
	tools, err := core.ToolsDir()
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.HasPrefix(tools, os.Getenv("HOME")+string(os.PathSeparator)) {
		t.Fatalf("ToolsDir %q is not under HOME %q", tools, os.Getenv("HOME"))
	}
}

// A `go build` started by a test must use the machine's caches, not fill a cold one under the temp HOME.
func TestGoCachesStayOutsideTheTempHome(t *testing.T) {
	for _, k := range []string{"GOCACHE", "GOMODCACHE"} {
		if v := os.Getenv(k); !filepath.IsAbs(v) || strings.HasPrefix(v, os.Getenv("HOME")+string(os.PathSeparator)) {
			t.Errorf("%s = %q, want a path outside HOME", k, v)
		}
	}
}
