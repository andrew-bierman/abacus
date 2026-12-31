package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/rex"
)

// The tripwire: no message abacus prints may tell the user to install a tool, run the old bundle
// script, or put anything on PATH. Every tool is built in; a problem is described, and the one fix
// is a folder to write to or a fresh download.
var (
	addonFixRE   = regexp.MustCompile(`\(or put [^)]+ on PATH\)`)
	bannedAdvice = regexp.MustCompile(`(?i)install|dev-bundle|make bundle|npm i|npx|scripts/|re-extract`)
	bannedPATH   = regexp.MustCompile(`\bPATH\b`)
	// A provider's name in a tab-facing header. "Board" is the tab's title; "message board" is the
	// noun a domain needs, so only the lowercase tool name counts.
	nameInHeader = regexp.MustCompile(`\b(bd|lambe|beads-lease|bv|abtop|board)\b`)
)

// domainHeaderTexts is every reason and how-to-connect in the status JSON's domains section: the
// tab-facing headers, where no provider name may appear.
func domainHeaderTexts(t *testing.T, e Env) []string {
	t.Helper()
	var o, er bytes.Buffer
	cli.Run([]string{"status", "--json"}, cli.Deps{Out: &o, Err: &er, Version: "1.2.3", Config: e.Config,
		Build: func(op cli.Options) *core.Registry { return Build(op, e) }})
	var doc struct {
		Domains any `json:"domains"`
	}
	if err := json.Unmarshal(o.Bytes(), &doc); err != nil {
		t.Fatalf("status --json: %v\n%s", err, o.String())
	}
	var texts []string
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				if s, ok := val.(string); ok && (k == "reason" || k == "how_to_connect") {
					texts = append(texts, s)
				}
				walk(val)
			}
		case []any:
			for _, val := range x {
				walk(val)
			}
		}
	}
	walk(doc.Domains)
	return texts
}

func runAll(t *testing.T, e Env) string {
	t.Helper()
	var all strings.Builder
	for _, args := range [][]string{
		{"doctor"}, {"status"}, {"version"}, {"setup", "--dry-run"}, {"tasks"}, {"leases"}, {"queues"}, {"board"}, {"agents"},
		{"doctor", "--json"}, {"status", "--json"}, {"rex", "layout", "--dry-run"},
	} {
		var o, er bytes.Buffer
		cli.Run(args, cli.Deps{Out: &o, Err: &er, Version: "1.2.3", Config: e.Config,
			Build: func(op cli.Options) *core.Registry { return Build(op, e) }})
		all.WriteString("$ " + strings.Join(args, " ") + "\n" + o.String() + er.String() + "\n")
	}
	return all.String()
}

// scrubTemp removes the test's temp folder from text: its random name (mktemp in CI) can hold any letters, "npx" included.
func scrubTemp(s string) string {
	for _, d := range []string{os.TempDir(), "/tmp", "/private/var"} {
		if r, err := filepath.EvalSymlinks(d); err == nil && r != d {
			s = strings.ReplaceAll(s, r, "<tmp>")
		}
		s = strings.ReplaceAll(s, d, "<tmp>")
	}
	return s
}

func assertNoAdvice(t *testing.T, state, out string, allowPATH bool) {
	t.Helper()
	// Paths that the test itself created are not advice.
	for _, line := range strings.Split(scrubTemp(out), "\n") {
		line = strings.ReplaceAll(line, "abacus addon install", "ADDON")
		line = strings.ReplaceAll(line, "is not installed", "is absent")
		line = strings.ReplaceAll(line, "not installed", "absent")
		line = strings.ReplaceAll(line, `"not_installed"`, `"absent"`) // a JSON key, not advice
		// Board has no release binary: its one honest fix is the pinned npm command.
		line = strings.ReplaceAll(line, "Put board on PATH, or run `npm install -g @vercel/board@0.54.0`", "ADDON")
		line = addonFixRE.ReplaceAllString(line, "")
		if m := bannedAdvice.FindString(line); m != "" {
			t.Errorf("%s: %q appears in %q", state, m, line)
		}
		if !allowPATH && bannedPATH.MatchString(line) {
			t.Errorf("%s: PATH appears in %q", state, line)
		}
	}
}

func scripts(t *testing.T) {
	t.Helper()
	const tag = "addon"
	body := map[string]string{
		"bd":          `echo '{"version":"` + tag + `","schema_version":1}'`,
		"lambe":       "case \"$1\" in\n  version) echo '{\"version\":\"" + tag + "\",\"api_version\":1}' ;;\n  doctor) echo '[]' ;;\nesac",
		"beads-lease": `echo '{"api_version":1,"version":"` + tag + `"}'`,
		"abtop":       `echo '{"sessions":[]}'`,
		"board":       "case \"$1\" in\n  --help) printf \"board 0.54.0: your Vercel team\\'s message board, for people and agents\\n\\nusage: board <command>\\n\" ;;\nesac",
	}
	for n, b := range body {
		if _, err := core.InstallTestAddon(n, "#!/bin/sh\n"+b+"\n"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTripwireNoAdviceInAnyState(t *testing.T) {
	empty := t.TempDir()
	core.SidecarDirs = func() []string { return []string{empty} }
	t.Cleanup(func() { core.SidecarDirs = func() []string { return nil } })
	t.Cleanup(core.CleanupSidecarEnv)

	t.Run("development build, no tools", func(t *testing.T) {
		t.Setenv(core.ToolsDirEnv, t.TempDir())
		t.Setenv("PATH", empty)
		out := runAll(t, env(t, nil))
		if !strings.Contains(out, "abacus addon install") {
			t.Fatal("Doctor should say how to add a tool")
		}
		assertNoAdvice(t, "dev build", out, false)
		for _, s := range domainHeaderTexts(t, env(t, nil)) {
			if strings.Contains(s, "abacus addon install") {
				continue // naming the tool inside the one fix is the point
			}
			if m := nameInHeader.FindString(strings.ReplaceAll(s, "message board", "")); m != "" {
				t.Errorf("dev build: domain header %q names %q", s, m)
			}
		}
		// The development-build line is only in Doctor's summary, never in a domain's output.
		for _, cmd := range []string{"tasks", "leases", "queues", "board"} {
			if seg := between(out, "$ "+cmd+"\n", "\n$ "); strings.Contains(seg, "not built in") {
				t.Errorf("%s output carries the development-build line:\n%s", cmd, seg)
			}
		}
	})
	t.Run("development build, tools found on PATH", func(t *testing.T) {
		t.Setenv(core.ToolsDirEnv, t.TempDir())
		t.Setenv("PATH", fakeBinDir(t, "dev")+string(os.PathListSeparator)+"/usr/bin:/bin")
		assertNoAdvice(t, "dev build with tools", runAll(t, env(t, nil)), true)
	})
	t.Run("built in and working", func(t *testing.T) {
		t.Setenv(core.ToolsDirEnv, filepath.Join(t.TempDir(), "tools"))
		scripts(t)
		t.Setenv("PATH", empty)
		out := runAll(t, env(t, nil))
		if !strings.Contains(out, "addon") || strings.Contains(out, "abacus-tools-") {
			t.Fatalf("%s", out)
		}
		assertNoAdvice(t, "embedded", out, false)
	})
	t.Run("built in but the folder cannot be written", func(t *testing.T) {
		blocker := filepath.Join(t.TempDir(), "file")
		os.WriteFile(blocker, []byte("x"), 0o600)
		t.Setenv(core.ToolsDirEnv, filepath.Join(blocker, "tools"))
		t.Setenv("PATH", empty)
		out := runAll(t, env(t, nil))
		if !strings.Contains(out, "abacus addon install") {
			t.Fatalf("%s", out)
		}
		assertNoAdvice(t, "embedded, unwritable", out, false)
	})
	t.Run("built in but damaged", func(t *testing.T) {
		tools := filepath.Join(t.TempDir(), "tools")
		t.Setenv(core.ToolsDirEnv, tools)
		scripts(t)
		os.WriteFile(filepath.Join(tools, "addons", "bd", "bd"), []byte("#!/bin/sh\nexit 1\n"), 0o700) // damaged: no longer answers
		t.Setenv("PATH", empty)
		out := runAll(t, env(t, nil))
		if !strings.Contains(out, "abacus addon install bd") {
			t.Fatalf("%s", out)
		}
		assertNoAdvice(t, "embedded, damaged", out, false)
	})
}

func between(s, from, to string) string {
	_, rest, ok := strings.Cut(s, from)
	if !ok {
		return ""
	}
	seg, _, _ := strings.Cut(rest, to)
	return seg
}

// Every rendered tab and state of the TUI (the golden renders) carries no such advice either.
func TestTripwireNoAdviceInAnyTuiRender(t *testing.T) {
	files, _ := filepath.Glob("../tui/testdata/golden/*.golden")
	if len(files) < 10 {
		t.Fatalf("expected the TUI golden renders, found %d", len(files))
	}
	for _, f := range files {
		b, _ := os.ReadFile(f)
		for _, line := range strings.Split(string(b), "\n") {
			if m := bannedAdvice.FindString(line); m != "" {
				t.Errorf("%s: %q in %q", filepath.Base(f), m, line)
			}
			if bannedPATH.MatchString(line) {
				t.Errorf("%s: PATH in %q", filepath.Base(f), line)
			}
		}
	}
}

// The user-facing constants and sentences, directly.
func TestBuiltInSentencesCarryNoAdvice(t *testing.T) {
	for _, embedded := range []bool{true, false} {
		if embedded {
			scripts(t)
		} else {
			t.Setenv(core.ToolsDirEnv, t.TempDir())
		}
		for _, tool := range core.KnownTools {
			for _, why := range []string{"", "could not write into /x: permission denied", "does not match what was built into abacus"} {
				s := core.AddonProblem(tool, why)
				s = strings.ReplaceAll(s, "`abacus addon install "+tool+"`", "")
				s = strings.ReplaceAll(s, "(or put "+tool+" on PATH)", "")
				s = strings.ReplaceAll(s, "Put board on PATH, or run `npm install -g @vercel/board@0.54.0`", "") // board's one honest fix
				s = strings.ReplaceAll(s, "is not installed", "is absent")
				if bannedAdvice.MatchString(s) || bannedPATH.MatchString(s) {
					t.Errorf("%q", s)
				}
			}
		}
		for _, s := range []string{core.HowToConnectBoard, core.BoardNotSetUp, core.BoardNotSignedIn, core.HowToConnectBoardDegraded, core.HowToConnectDegraded, core.HowToConnectInsights(), core.FullViewMissing, rex.HowToConnect} {
			s = strings.ReplaceAll(s, "`abacus addon install bd`", "")
			s = strings.ReplaceAll(s, "(or put bd on PATH)", "")
			s = strings.ReplaceAll(s, "is not installed", "is absent")
			if bannedAdvice.MatchString(s) || bannedPATH.MatchString(s) {
				t.Errorf("%q", s)
			}
		}
	}
}
