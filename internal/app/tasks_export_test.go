package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
)

func TestTasksExportThroughProductionRegistry(t *testing.T) {
	t.Setenv(core.ToolsDirEnv, t.TempDir())
	bin := fakeBinDir(t, "fixture")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/usr/bin:/bin")
	oldSidecars := core.SidecarDirs
	core.SidecarDirs = func() []string { return nil }
	t.Cleanup(func() { core.SidecarDirs = oldSidecars })

	log := filepath.Join(t.TempDir(), "bd.log")
	t.Setenv("ABACUS_TEST_BD_LOG", log)
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$ABACUS_TEST_BD_LOG"
if [ "$1" = "-C" ]; then
  shift 2
fi
case "$*" in
  "--readonly version --json") echo '{"version":"1.3.4","schema_version":1}' ;;
  "--readonly export") echo '{"id":"fixture-1","title":"one task","status":"closed","priority":2,"issue_type":"task"}' ;;
  *) exit 99 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "bd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	tracker := func() string {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, ".beads"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".beads", "metadata.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	for _, name := range []string{"flag", "working directory", "missing", "stale config"} {
		t.Run(name, func(t *testing.T) {
			vars := map[string]string{"ABACUS_ROOTS": tracker()}
			e := env(t, vars)
			args := []string{"tasks", "export", "--format", "json"}
			wantCalls := "--readonly version --json\n"
			wantError := ""
			switch name {
			case "flag":
				dir := tracker()
				args = append(args, "--tracker", dir)
				vars["ABACUS_BD_DIR"] = tracker()
				wantCalls += "-C " + dir + " --readonly export\n"
			case "working directory":
				e.Cwd = tracker()
				t.Chdir(e.Cwd)
				wantCalls += "--readonly export\n"
			case "missing":
				wantError = "--tracker DIR"
			case "stale config":
				gone := filepath.Join(t.TempDir(), "gone")
				if err := e.Config.Update(func(c *core.Config) error { return c.Set("tracker_dir", gone) }); err != nil {
					t.Fatal(err)
				}
				wantError = gone
			}
			if err := os.WriteFile(log, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			var out, stderr bytes.Buffer
			code := cli.Run(args, cli.Deps{Out: &out, Err: &stderr, Build: func(o cli.Options) *core.Registry {
				return Build(o, e)
			}})
			if wantError != "" {
				if code != core.ExitFail || out.Len() != 0 || !strings.Contains(stderr.String(), wantError) {
					t.Fatalf("exit %d, stdout %q, stderr %q", code, &out, &stderr)
				}
			} else if code != core.ExitOK || !strings.Contains(out.String(), "fixture-1") || !strings.Contains(out.String(), "closed") || stderr.Len() != 0 {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, &out, &stderr)
			}
			calls, err := os.ReadFile(log)
			if err != nil || string(calls) != wantCalls {
				t.Fatalf("bd calls %q, want %q (read: %v)", calls, wantCalls, err)
			}
		})
	}
}
