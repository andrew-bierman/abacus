package cli_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
)

// flagRow is one cell of the per-command flag table: the command line, the environment, the exit code and
// stderr the run must give, whether the help lists the flag under test, and whether providers may be built.
// A rejected row has wantBuild false: the flag set refuses it before any provider is constructed.
type flagRow struct {
	name       string
	args       []string
	env        map[string]string
	wantExit   int
	wantStderr string // substring of stderr ("" means nothing is checked)
	flag       string // the flag the row is about, without dashes ("" for none)
	wantHelp   bool   // `CMD --help` lists flag
	wantBuild  bool   // Build is called exactly when true
	wantDemo   bool   // when Build is called: its Options.Demo
}

// trackerFolder is a folder that passes the tracker check (it holds .beads/metadata.json).
func trackerFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".beads", "metadata.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// runFlagRow runs one row with a Build that records its calls and, on a row that must not build, fails the test.
func runFlagRow(t *testing.T, r flagRow, args []string) (code int, out, errOut string, built []cli.Options) {
	t.Helper()
	var o, e bytes.Buffer
	code = cli.Run(args, cli.Deps{
		Out: &o, Err: &e, Version: "test", Audit: &memAudit{},
		Getenv: func(k string) string { return r.env[k] },
		Build: func(op cli.Options) *core.Registry {
			built = append(built, op)
			return core.NewRegistry(ready("a"))
		},
		RunTUI: func([]core.Entry, string) error { return nil },
	})
	return code, o.String(), e.String(), built
}

// helpListsFlag reports whether a command's flag help has a line for --name.
func helpListsFlag(help, name string) bool {
	return regexp.MustCompile(`(?m)^  --` + regexp.QuoteMeta(name) + `\b`).MatchString(help)
}

// paceRepo is a throwaway git repository with one shipped commit, enough for `pace`. It scrubs
// inherited GIT_* variables so a test never commits into the checkout that launched it.
func paceRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	home := t.TempDir()
	env := []string{}
	for _, e := range os.Environ() {
		name, _, _ := strings.Cut(e, "=")
		if strings.HasPrefix(name, "GIT_") || name == "HOME" {
			continue
		}
		env = append(env, e)
	}
	env = append(env,
		"HOME="+home,
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
	)
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test"},
		{"commit", "--allow-empty", "-q", "-m", "feat: initial"},
	} {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

func TestPerCommandFlagTable(t *testing.T) {
	tracker := trackerFolder(t)
	emptyRepo := t.TempDir()
	const notDefined = "flag provided but not defined: -"
	rows := []flagRow{
		// version reports this build: no fixtures, no tracker, no daemon config; ABACUS_DEMO is ignored.
		{name: "version --demo", args: []string{"version", "--demo"}, wantExit: 2, wantStderr: "version: --demo does not apply: version reports this build", flag: "demo"},
		{name: "version --json", args: []string{"version", "--json"}, wantExit: 0, wantBuild: true, flag: "json", wantHelp: true},
		{name: "version --lambe-config", args: []string{"version", "--lambe-config", "x"}, wantExit: 2, wantStderr: notDefined + "lambe-config", flag: "lambe-config"},
		{name: "version --tracker", args: []string{"version", "--tracker", tracker}, wantExit: 2, wantStderr: notDefined + "tracker", flag: "tracker"},
		{name: "version --tab", args: []string{"version", "--tab", "board"}, wantExit: 2, wantStderr: notDefined + "tab", flag: "tab"},
		{name: "version bogus", args: []string{"version", "--bogus"}, wantExit: 2, wantStderr: notDefined + "bogus", flag: "bogus"},
		{name: "ABACUS_DEMO=1 version", args: []string{"version"}, env: map[string]string{"ABACUS_DEMO": "1"}, wantExit: 0, wantBuild: true, wantDemo: false},

		// doctor: --demo short-circuits to a demo report (no build); --tracker and --lambe-config are kept.
		{name: "doctor --demo", args: []string{"doctor", "--demo"}, wantExit: 0, flag: "demo", wantHelp: true},
		{name: "doctor --json", args: []string{"doctor", "--json"}, wantExit: 0, wantBuild: true, flag: "json", wantHelp: true},
		{name: "doctor --lambe-config", args: []string{"doctor", "--lambe-config", "x"}, wantExit: 0, wantBuild: true, flag: "lambe-config", wantHelp: true},
		{name: "doctor --tracker", args: []string{"doctor", "--tracker", tracker}, wantExit: 0, wantBuild: true, flag: "tracker", wantHelp: true},
		{name: "doctor --verbose", args: []string{"doctor", "--verbose"}, wantExit: 0, wantBuild: true, flag: "verbose", wantHelp: true},
		{name: "doctor --repo", args: []string{"doctor", "--repo", emptyRepo}, wantExit: 1, flag: "repo", wantHelp: true},
		{name: "doctor --repo --json", args: []string{"doctor", "--repo", emptyRepo, "--json"}, wantExit: 1, flag: "json", wantHelp: true},
		{name: "doctor --repo empty", args: []string{"doctor", "--repo", ""}, wantExit: 2, wantStderr: "doctor: --repo needs a folder", flag: "repo", wantHelp: true},
		{name: "doctor --tab", args: []string{"doctor", "--tab", "board"}, wantExit: 2, wantStderr: notDefined + "tab", flag: "tab"},
		{name: "doctor bogus", args: []string{"doctor", "--bogus"}, wantExit: 2, wantStderr: notDefined + "bogus", flag: "bogus"},

		// pace: read-only repo metrics; --repo and --limits are its own flags, no --demo/--tracker/--lambe-config.
		// A folder that is not a git repository is refused (exit 1), after the flags parse.
		{name: "pace --json", args: []string{"pace", "--json", "--repo", emptyRepo}, wantExit: 1, flag: "json", wantHelp: true},
		{name: "pace --repo", args: []string{"pace", "--repo", emptyRepo}, wantExit: 1, flag: "repo", wantHelp: true},
		{name: "pace --limits", args: []string{"pace", "--repo", emptyRepo, "--limits", filepath.Join(emptyRepo, "limits.json")}, wantExit: 1, flag: "limits", wantHelp: true},
		{name: "pace --demo", args: []string{"pace", "--demo"}, wantExit: 2, wantStderr: notDefined + "demo", flag: "demo"},
		{name: "pace --tracker", args: []string{"pace", "--tracker", tracker}, wantExit: 2, wantStderr: notDefined + "tracker", flag: "tracker"},
		{name: "pace --lambe-config", args: []string{"pace", "--lambe-config", "x"}, wantExit: 2, wantStderr: notDefined + "lambe-config", flag: "lambe-config"},
		{name: "pace --repo empty", args: []string{"pace", "--repo", ""}, wantExit: 2, wantStderr: "pace: --repo needs a folder", flag: "repo", wantHelp: true},
		{name: "pace bogus", args: []string{"pace", "--bogus"}, wantExit: 2, wantStderr: notDefined + "bogus", flag: "bogus"},

		// status: --demo is a real fixture run; --tracker and --lambe-config are kept.
		{name: "status --demo", args: []string{"status", "--demo"}, wantExit: 0, wantBuild: true, wantDemo: true, flag: "demo", wantHelp: true},
		{name: "status --json", args: []string{"status", "--json"}, wantExit: 0, wantBuild: true, flag: "json", wantHelp: true},
		{name: "status --lambe-config", args: []string{"status", "--lambe-config", "x"}, wantExit: 0, wantBuild: true, flag: "lambe-config", wantHelp: true},
		{name: "status --tracker", args: []string{"status", "--tracker", tracker}, wantExit: 0, wantBuild: true, flag: "tracker", wantHelp: true},
		{name: "status --repo", args: []string{"status", "--repo", "andrew-bierman/abacus"}, wantExit: 0, wantBuild: true, flag: "repo", wantHelp: true},
		{name: "status --repo bad", args: []string{"status", "--repo", "not-a-slug"}, wantExit: 2, wantStderr: "--repo:", flag: "repo", wantHelp: true},
		{name: "status --repo demo conflict", args: []string{"status", "--demo", "--repo", "andrew-bierman/abacus"}, wantExit: 2, wantStderr: "demo", flag: "repo", wantHelp: true},
		{name: "status --repo tracker conflict", args: []string{"status", "--tracker", tracker, "--repo", "andrew-bierman/abacus"}, wantExit: 2, wantStderr: "opposites", flag: "repo", wantHelp: true},
		{name: "status --config", args: []string{"status", "--config", filepath.Join(emptyRepo, "config.toml")}, wantExit: 0, wantBuild: true, flag: "config", wantHelp: true},
		{name: "status --config empty", args: []string{"status", "--config", ""}, wantExit: 2, wantStderr: "--config needs", flag: "config", wantHelp: true},
		{name: "status --config demo conflict", args: []string{"status", "--demo", "--config", filepath.Join(emptyRepo, "config.toml")}, wantExit: 2, wantStderr: "demo", flag: "config", wantHelp: true},
		{name: "status --tab", args: []string{"status", "--tab", "board"}, wantExit: 2, wantStderr: notDefined + "tab", flag: "tab"},
		{name: "status bogus", args: []string{"status", "--bogus"}, wantExit: 2, wantStderr: notDefined + "bogus", flag: "bogus"},

		// tui: --demo, --tab and --lambe-config are kept; --tracker is not in its flag set (rejected today).
		// tui has no JSON form: --json is rejected and its help does not list it.
		{name: "tui --demo", args: []string{"tui", "--demo"}, wantExit: 0, wantBuild: true, wantDemo: true, flag: "demo", wantHelp: true},
		{name: "tui --json", args: []string{"tui", "--json"}, wantExit: 2, wantStderr: notDefined + "json", flag: "json"},
		{name: "tui --lambe-config", args: []string{"tui", "--lambe-config", "x"}, wantExit: 0, wantBuild: true, flag: "lambe-config", wantHelp: true},
		{name: "tui --tracker", args: []string{"tui", "--tracker", tracker}, wantExit: 2, wantStderr: notDefined + "tracker", flag: "tracker"},
		{name: "tui --tab", args: []string{"tui", "--tab", "board"}, wantExit: 0, wantBuild: true, flag: "tab", wantHelp: true},
		{name: "tui --repo", args: []string{"tui", "--repo", "andrew-bierman/abacus"}, wantExit: 0, wantBuild: true, flag: "repo", wantHelp: true},
		{name: "tui --config", args: []string{"tui", "--config", filepath.Join(emptyRepo, "config.toml")}, wantExit: 0, wantBuild: true, flag: "config", wantHelp: true},
		{name: "tui --tab bogus value", args: []string{"tui", "--tab", "nope"}, wantExit: 2, wantStderr: "tui: --tab takes", flag: "tab", wantHelp: true},
		{name: "tui bogus", args: []string{"tui", "--bogus"}, wantExit: 2, wantStderr: notDefined + "bogus", flag: "bogus"},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			code, out, errOut, built := runFlagRow(t, r, r.args)
			if code != r.wantExit {
				t.Errorf("exit %d, want %d (stdout %q, stderr %q)", code, r.wantExit, out, errOut)
			}
			if r.wantStderr != "" && !strings.Contains(errOut, r.wantStderr) {
				t.Errorf("stderr %q does not contain %q", errOut, r.wantStderr)
			}
			if got := len(built) > 0; got != r.wantBuild {
				t.Errorf("Build called = %v, want %v", got, r.wantBuild)
			}
			if r.wantBuild && len(built) > 0 && built[0].Demo != r.wantDemo {
				t.Errorf("Build Demo = %v, want %v", built[0].Demo, r.wantDemo)
			}
			if r.flag == "" {
				return
			}
			_, help, helpErr := run(t, nil, append(append([]string{}, r.args[:1]...), "--help")...)
			if helpErr != "" {
				t.Errorf("%s --help wrote to stderr: %q", r.args[0], helpErr)
			}
			if got := helpListsFlag(help, r.flag); got != r.wantHelp {
				t.Errorf("%s --help lists --%s = %v, want %v:\n%s", r.args[0], r.flag, got, r.wantHelp, help)
			}
		})
	}
	// ABACUS_DEMO applies to the commands that read data, and is ignored by version (the env row above).
	t.Run("ABACUS_DEMO=1 status", func(t *testing.T) {
		r := flagRow{args: []string{"status"}, env: map[string]string{"ABACUS_DEMO": "1"}, wantBuild: true, wantDemo: true}
		if _, _, _, built := runFlagRow(t, r, r.args); len(built) != 1 || !built[0].Demo {
			t.Errorf("status under ABACUS_DEMO=1 did not build demo providers: %+v", built)
		}
	})
}

// The help of each command that takes the shared flags lists exactly the flags its flag set accepts.
func TestHelpListsExactlyTheAcceptedFlags(t *testing.T) {
	want := map[string][]string{
		"version": {"json"},
		"doctor":  {"config", "demo", "json", "lambe-config", "repo", "tracker", "verbose"},
		"pace":    {"json", "limits", "repo"},
		"status":  {"all", "config", "demo", "json", "lambe-config", "repo", "root", "tracker"},
		"tui":     {"config", "demo", "lambe-config", "repo", "tab"},
	}
	flagName := regexp.MustCompile(`(?m)^  --([a-z-]+)`)
	for cmd, flags := range want {
		_, help, _ := run(t, nil, cmd, "--help")
		var got []string
		for _, m := range flagName.FindAllStringSubmatch(help, -1) {
			got = append(got, m[1])
		}
		sort.Strings(got)
		if strings.Join(got, ",") != strings.Join(flags, ",") {
			t.Errorf("%s --help lists %v, want %v", cmd, got, flags)
		}
	}
}

// Audit of the other top-level commands, as they stand. accepted is what each takes today; every other flag
// in the probe set must be refused (exit 2) before the command runs. A command that takes no flags at all
// (licenses, completion) refuses with its own usage error, which is also exit 2.
// rex and update are not probed: `rex --demo` and `update --demo` are refused by the demo gate (they change things), before any flag parse.
var otherCommands = map[string][]string{
	"tasks":      {"demo", "json", "tracker", "lambe-config"}, // the summary; the verbs take their own flags
	"leases":     {"demo", "json", "lambe-config"},
	"queues":     {"demo", "json", "lambe-config"},
	"board":      {"demo", "json", "lambe-config"}, // the summary; post and reply take their own flags
	"agents":     {"demo", "json"},
	"factory":    {"demo", "json"},
	"pace":       {"json"},
	"sessions":   {"demo", "json"},
	"monitor":    {"demo"},
	"search":     {"demo", "json", "tracker", "lambe-config"},
	"setup":      {"demo", "json", "lambe-config", "yes", "dry-run"},
	"config":     {"demo", "json"},
	"schema":     {"json"},
	"serve":      {"demo", "tracker", "lambe-config"},
	"licenses":   {},
	"completion": {},
}

var probeFlags = []string{"demo", "json", "tracker", "lambe-config", "yes", "dry-run"}

func TestOtherCommandsRefuseFlagsTheyDoNotTake(t *testing.T) {
	for cmd, accepted := range otherCommands {
		for _, f := range probeFlags {
			if contains(accepted, f) {
				continue
			}
			t.Run(cmd+" --"+f, func(t *testing.T) {
				var o, e bytes.Buffer
				code := cli.Run([]string{cmd, "--" + f, "x"}, cli.Deps{
					Out: &o, Err: &e, Version: "test", Audit: &memAudit{},
					Build: func(cli.Options) *core.Registry {
						t.Errorf("%s --%s built providers", cmd, f)
						return core.NewRegistry()
					},
				})
				if code != core.ExitUsage {
					t.Errorf("exit %d, want %d (stdout %q, stderr %q)", code, core.ExitUsage, o.String(), e.String())
				}
				if !strings.Contains(e.String(), f) && !strings.Contains(e.String(), "usage") {
					t.Errorf("stderr %q does not name --%s", e.String(), f)
				}
			})
		}
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
