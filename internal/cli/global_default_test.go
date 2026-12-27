package cli_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/bd"
	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
)

// exportOnly answers version and `-C DIR --readonly export` (one issue named after the folder).
type exportOnly struct{}

func (exportOnly) Run(_ context.Context, _ string, args ...string) ([]byte, int, error) {
	if len(args) == 3 && args[2] == "--json" {
		return []byte(`{"version":"1.3.4","schema_version":1}`), 0, nil
	}
	if len(args) == 4 && args[0] == "-C" && args[3] == "export" {
		n := filepath.Base(args[1])
		return []byte(fmt.Sprintf(`{"id":"%s-1","title":"task in %s","status":"open","priority":2,"issue_type":"task"}`+"\n", n, n)), 0, nil
	}
	return nil, -1, fmt.Errorf("unexpected argv %q", args)
}

// With no tracker selected and no config, tasks list shows every project found; --project narrows it.
func TestTasksListIsGlobalByDefaultAndProjectFilters(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("LAMBE_STATE_DIR", t.TempDir())
	t.Setenv("ABACUS_BD_DIR", "")
	root := t.TempDir()
	for _, p := range []string{"alpha", "beta", "gamma", "my project", "x,beta"} {
		d := filepath.Join(root, p, ".beads")
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "metadata.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(t.TempDir()) // not inside a tracker
	run := func(args ...string) (int, string, string) {
		var o, e bytes.Buffer
		code := cli.Run(args, cli.Deps{Out: &o, Err: &e, Version: "0.0.0-test", Audit: &memAudit{},
			Config: core.ConfigStore{Path: filepath.Join(home, "abacus", "config.json")},
			Build: func(cli.Options) *core.Registry {
				return core.NewRegistry(bd.New(bd.Options{LookPath: func(string) (string, error) { return "/fake/bd", nil }, Runner: exportOnly{},
					Where: func() ([]string, []string) { return []string{root}, nil }}))
			}})
		return code, o.String(), e.String()
	}
	code, out, e := run("tasks", "list")
	if code != 0 || !strings.Contains(out, "alpha:alpha-1") || !strings.Contains(out, "beta:beta-1") || !strings.Contains(out, "gamma:gamma-1") {
		t.Fatalf("all projects expected: %d %q %q", code, out, e)
	}
	code, out, e = run("tasks", "list", "--project", "beta")
	if code != 0 || !strings.Contains(out, "beta:beta-1") || strings.Contains(out, "alpha:") || strings.Contains(out, "gamma:") {
		t.Fatalf("only beta expected: %d %q %q", code, out, e)
	}
	// a name is a name, whatever the query grammar would make of its spaces and commas
	for _, name := range []string{"my project", "x,beta"} {
		for _, verb := range []string{"list", "board"} {
			code, out, e = run("tasks", verb, "--project", name)
			if code != 0 || !strings.Contains(out, "task in "+name) || strings.Contains(out, "beta:beta-1") {
				t.Errorf("tasks %s --project %q: only that project expected: %d %q %q", verb, name, code, out, e)
			}
		}
	}
}
