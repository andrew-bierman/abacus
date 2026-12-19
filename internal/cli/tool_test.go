package cli_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
	"github.com/andrew-bierman/abacus/skills"
)

// stubTool is a module whose tool is a shell script that reports how it was run.
type stubTool struct {
	*modtest.Fake
	bin   string
	pre   []string
	err   error
	scope *core.BridgeScope
}

func (s *stubTool) Bridge(_ context.Context, sc core.BridgeScope) (core.BridgeSpec, error) {
	s.scope = &sc
	return core.BridgeSpec{Bin: s.bin, Pre: s.pre, Env: []string{"STUB_SET=yes"}}, s.err
}

func newStub(t *testing.T) *stubTool {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell stub")
	}
	bin := filepath.Join(t.TempDir(), "bd")
	script := "#!/bin/sh\necho \"args:$*\"\necho \"set:$STUB_SET actor:$BEADS_ACTOR\"\necho oops >&2\nread line; echo \"in:$line\"\ncase \"$1\" in exit*) exit \"${1#exit}\";; esac\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return &stubTool{Fake: &modtest.Fake{IDStr: "bd", Det: core.Detection{State: core.Ready, Version: "1"}}, bin: bin}
}

func runTool(t *testing.T, s *stubTool, stdin string, args ...string) (int, string, string) {
	t.Helper()
	t.Setenv("BEADS_ACTOR", "")
	var o, e bytes.Buffer
	code := cli.Run(append([]string{"tool"}, args...), cli.Deps{
		Out: &o, Err: &e, In: strings.NewReader(stdin), Version: "test",
		Config: core.ConfigStore{Path: filepath.Join(t.TempDir(), "config.json")},
		Build:  func(cli.Options) *core.Registry { return core.NewRegistry(s) },
	})
	return code, o.String(), e.String()
}

func TestToolPassesArgsStdinStreamsAndExitCodeThroughUntouched(t *testing.T) {
	s := newStub(t)
	s.pre = []string{"-C", "/proj"}
	code, out, errOut := runTool(t, s, "hello\n", "bd", "--", "list", "--json", "--help", "-x=1", "a b")
	if code != 0 {
		t.Fatalf("code %d %q", code, errOut)
	}
	// abacus's prefix first, then the caller's words exactly as given (including --help and --json)
	for _, want := range []string{"args:-C /proj list --json --help -x=1 a b", "set:yes", "in:hello"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q: %q", want, out)
		}
	}
	if s.scope.Actor == "" {
		t.Error("a default actor is provided")
	}
	if errOut != "oops\n" {
		t.Errorf("stderr passes through unchanged: %q", errOut)
	}
	s.pre = nil
	if code, _, _ := runTool(t, s, "", "bd", "exit7"); code != 7 {
		t.Errorf("the tool's exit code is the exit code: %d", code)
	}
}

func TestToolHelpIsTheToolsOwnAndNoErrorDocumentFollowsItsFailure(t *testing.T) {
	s := newStub(t)
	_, out, _ := runTool(t, s, "", "bd", "--help")
	if !strings.Contains(out, "args:--help") || strings.Contains(out, "usage: abacus tool") {
		t.Errorf("--help belongs to the tool: %q", out)
	}
	if !s.scope.Unscoped {
		t.Error("a help request needs no tracker")
	}
	code, out, _ := runTool(t, s, "", "bd", "exit3", "--json")
	if code != 3 || strings.Contains(out, `"error"`) {
		t.Errorf("code %d, stdout %q", code, out)
	}
}

func TestToolScopeFlagsComeBeforeTheToolsArguments(t *testing.T) {
	s := newStub(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".beads", "metadata.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, out, errOut := runTool(t, s, "", "bd", "--tracker", dir, "list", "--tracker", "kept")
	if s.scope == nil || s.scope.Dir != dir {
		t.Fatalf("scope %+v %q", s.scope, errOut)
	}
	if !strings.Contains(out, "args:list --tracker kept") {
		t.Errorf("a flag after the tool's arguments is the tool's: %q", out)
	}
	if code, _, e := runTool(t, s, "", "bd", "--project", "a", "--tracker", dir, "list"); code != 2 || !strings.Contains(e, "use one") {
		t.Errorf("both: %d %q", code, e)
	}
	if code, _, e := runTool(t, s, "", "bd", "--project"); code != 2 || !strings.Contains(e, "needs a value") {
		t.Errorf("no value: %d %q", code, e)
	}
}

func TestToolRefusalFromTheModuleIsShownAndNothingRuns(t *testing.T) {
	s := newStub(t)
	s.err = os.ErrInvalid
	code, out, errOut := runTool(t, s, "", "bd", "list")
	if code == 0 || out != "" || !strings.Contains(errOut, "tool bd:") {
		t.Errorf("%d %q %q", code, out, errOut)
	}
	if code, _, e := runTool(t, s, "", "nosuch"); code != 2 || !strings.Contains(e, "unknown tool") {
		t.Errorf("%d %q", code, e)
	}
}

func TestToolListJSON(t *testing.T) {
	s := newStub(t)
	var o, e bytes.Buffer
	code := cli.Run([]string{"tool", "list", "--json"}, cli.Deps{Out: &o, Err: &e, Version: "test",
		Build: func(cli.Options) *core.Registry { return core.NewRegistry(s) }})
	if code != 0 || !strings.Contains(o.String(), `"name": "bd"`) || !strings.Contains(o.String(), `"schema_version": 1`) || !strings.Contains(o.String(), `"state": "absent"`) {
		t.Fatalf("%d %s %s", code, o.String(), e.String())
	}
}

// The skill tells agents which commands to run; every `abacus WORD` in it must be a real command.
func TestSkillCommandsExist(t *testing.T) {
	var help bytes.Buffer
	cli.Run([]string{"--help"}, cli.Deps{Out: &help})
	if !strings.HasPrefix(skills.Abacus, "---\nname: abacus\ndescription: ") {
		t.Fatal("the skill needs frontmatter with name and description")
	}
	words := map[string]bool{}
	for _, f := range strings.Fields(help.String()) {
		words[f] = true
	}
	seen := 0
	for _, line := range strings.Split(skills.Abacus, "\n") {
		for _, part := range strings.Split(line, "`")[1:] {
			f := strings.Fields(part)
			if len(f) < 2 || f[0] != "abacus" {
				continue
			}
			seen++
			if !words[f[1]] {
				t.Errorf("the skill runs `abacus %s`, which is not in `abacus` help", f[1])
			}
			if f[1] == "tool" && len(f) > 2 && f[2] != "list" && !strings.HasPrefix(f[2], "NAME") {
				known := false
				for _, tl := range core.BridgeTools {
					known = known || tl.Name == f[2]
				}
				if !known {
					t.Errorf("the skill runs `abacus tool %s`: not a tool", f[2])
				}
			}
		}
	}
	if seen < 5 {
		t.Fatalf("expected the skill to name commands, saw %d", seen)
	}
}

func TestSkillShowAndInstall(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	var o, e bytes.Buffer
	d := func(in string) cli.Deps {
		o.Reset()
		e.Reset()
		return cli.Deps{Out: &o, Err: &e, In: strings.NewReader(in), Version: "test"}
	}
	if code := cli.Run([]string{"skill", "show"}, d("")); code != 0 || o.String() != skills.Abacus {
		t.Fatalf("show prints the embedded skill: %d", code)
	}
	if code := cli.Run([]string{"skill", "install", "--dry-run"}, d("")); code != 0 {
		t.Fatal(e.String())
	}
	target := filepath.Join(home, ".claude", "skills", "abacus", "SKILL.md")
	if _, err := os.Stat(target); err == nil {
		t.Fatal("--dry-run wrote")
	}
	if code := cli.Run([]string{"skill", "install"}, d("n\n")); code == 0 {
		t.Fatal("not confirmed must not install")
	}
	if _, err := os.Stat(target); err == nil {
		t.Fatal("declined, yet written")
	}
	if code := cli.Run([]string{"skill", "install"}, d("y\n")); code != 0 {
		t.Fatal(e.String())
	}
	for _, p := range []string{target, filepath.Join(home, ".agents", "skills", "abacus", "SKILL.md")} {
		if b, err := os.ReadFile(p); err != nil || string(b) != skills.Abacus {
			t.Fatalf("%s: %v", p, err)
		}
	}
	if err := os.WriteFile(target, []byte("---\nname: other\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := cli.Run([]string{"skill", "install", "--yes"}, d("")); code == 0 {
		t.Fatal("a SKILL.md that is not abacus's must not be replaced")
	}
}
