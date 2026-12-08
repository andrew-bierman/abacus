package bd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

func tracker(t *testing.T, root, name string) string {
	t.Helper()
	d := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Join(d, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, ".beads", "metadata.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestBridgeNeverGuessesBetweenProjects(t *testing.T) {
	t.Chdir(t.TempDir())
	root := t.TempDir()
	a, b := tracker(t, root, "alpha"), tracker(t, root, "beta")
	m := New(Options{Where: func() ([]string, []string) { return nil, []string{a, b} }})
	ctx := context.Background()

	_, err := m.Bridge(ctx, core.BridgeScope{})
	if err == nil || !strings.Contains(err.Error(), "which project? use --project NAME (one of: alpha, beta") {
		t.Fatalf("several projects and none chosen must refuse and name them: %v", err)
	}
	if sp, err := m.Bridge(ctx, core.BridgeScope{Unscoped: true}); err != nil || len(sp.Pre) != 0 {
		t.Fatalf("a help request needs no project: %+v %v", sp, err)
	}
	sp, err := m.Bridge(ctx, core.BridgeScope{Dir: b, Actor: "ada"})
	if err != nil || strings.Join(sp.Pre, " ") != "-C "+b || strings.Join(sp.Env, " ") != "BEADS_ACTOR=ada" {
		t.Fatalf("a chosen project is passed as -C: %+v %v", sp, err)
	}
	one := New(Options{Where: func() ([]string, []string) { return nil, []string{a} }})
	if sp, err := one.Bridge(ctx, core.BridgeScope{}); err != nil || len(sp.Pre) != 2 || sp.Pre[1] != real(t, a) {
		t.Fatalf("a single project is unambiguous: %+v %v", sp, err)
	}
	if _, err := New(Options{}).Bridge(ctx, core.BridgeScope{}); err == nil {
		t.Fatal("no project at all must refuse")
	}
	inside := New(Options{})
	t.Chdir(a)
	if sp, err := inside.Bridge(ctx, core.BridgeScope{}); err != nil || len(sp.Pre) != 0 {
		t.Fatalf("inside a project bd finds it itself: %+v %v", sp, err)
	}
}

func real(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
