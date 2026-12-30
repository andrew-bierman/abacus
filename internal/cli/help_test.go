package cli_test

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
)

// Every command the usage lists answers --help and `help CMD` on stdout with exit 0 and nothing on stderr,
// and the tasks verbs each have their own usage line.
func TestHelpForEveryCommandAndVerb(t *testing.T) {
	code, usageOut, errOut := run(t, nil, "--help")
	if code != 0 || errOut != "" || !strings.Contains(usageOut, "exit codes:") {
		t.Fatalf("--help: code=%d err=%q", code, errOut)
	}
	cmds := regexp.MustCompile(`(?m)^  ([a-z]+) {2,}`).FindAllStringSubmatch(usageOut, -1)
	if len(cmds) < 14 {
		t.Fatalf("usage lists %d commands:\n%s", len(cmds), usageOut)
	}
	for _, c := range cmds {
		assertHelpParity(t, []string{c[1]})
	}
	for _, v := range []string{"list", "show", "board", "graph", "history", "create", "update", "close", "reopen", "label", "assign", "priority", "dep", "comment", "bulk"} {
		assertHelpParity(t, []string{"tasks", v})
	}
}

func assertHelpParity(t *testing.T, command []string) {
	t.Helper()
	t.Run(strings.Join(command, " "), func(t *testing.T) {
		var want string
		for _, args := range [][]string{
			append(append([]string{}, command...), "--help"),
			append([]string{"help"}, command...),
		} {
			var out, errOut bytes.Buffer
			code := cli.Run(args, cli.Deps{
				Out: &out, Err: &errOut,
				Build: func(cli.Options) *core.Registry {
					t.Fatalf("%v initialized providers", args)
					return nil
				},
			})
			got := out.String()
			if code != 0 || errOut.Len() != 0 || !strings.Contains(strings.ToLower(got), "usage") {
				t.Errorf("%v: code=%d out=%q err=%q", args, code, got, errOut.String())
			}
			if command[0] == "search" && (!strings.Contains(got, "--domain") || !strings.Contains(got, "--limit")) {
				t.Errorf("%v: missing search flags in %q", args, got)
			}
			if want == "" {
				want = got
			} else if got != want {
				t.Errorf("%v: help differs from --help:\ngot %q\nwant %q", args, got, want)
			}
		}
	})
}

func TestHelpTopLevelAndUnknownCommand(t *testing.T) {
	_, usage, _ := run(t, nil, "--help")
	for _, text := range []string{
		"abacus tasks export --format json|csv|markdown",
		"see each command's help for --json support",
	} {
		if !strings.Contains(usage, text) {
			t.Errorf("top-level help is missing %q", text)
		}
	}
	for _, tc := range []struct {
		args   []string
		prefix string
	}{
		{[]string{"help"}, ""},
		{[]string{"-h"}, ""},
	} {
		code, out, errOut := run(t, nil, tc.args...)
		if code != 0 || errOut != "" || out != tc.prefix+usage {
			t.Errorf("%v: code=%d out=%q err=%q", tc.args, code, out, errOut)
		}
	}
}

// Asking for help on a command that does not exist (or passing an unknown command/flag) is a
// concise usage error naming that command or flag, without dumping the full usage text.
func TestHelpOnAnUnknownCommandIsAUsageError(t *testing.T) {
	for _, args := range [][]string{{"help", "unknown-command"}, {"unknown-command", "--help"}, {"unknown-command"}} {
		code, out, errOut := run(t, nil, args...)
		lines := strings.Split(strings.TrimSpace(errOut), "\n")
		if code != core.ExitUsage || out != "" || strings.Contains(errOut, "usage:") || len(lines) >= 5 ||
			lines[0] != `abacus: unknown command "unknown-command" (abacus --help lists them)` {
			t.Errorf("%v: code=%d out=%q err=%q", args, code, out, errOut)
		}
	}

	code, out, errOut := run(t, nil, "--badflag")
	lines := strings.Split(strings.TrimSpace(errOut), "\n")
	if code != core.ExitUsage || out != "" || strings.Contains(errOut, "usage:") || len(lines) >= 5 ||
		!strings.Contains(lines[0], `unknown flag "--badflag"`) {
		t.Errorf("--badflag: code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestVersionFlagsMatchVersionCommand(t *testing.T) {
	wantCode, wantOut, wantErr := run(t, nil, "version")
	if wantCode != core.ExitOK || wantErr != "" || !strings.HasPrefix(wantOut, "abacus test") {
		t.Fatalf("version: code=%d out=%q err=%q", wantCode, wantOut, wantErr)
	}
	for _, args := range [][]string{{"--version"}, {"-V"}} {
		code, out, errOut := run(t, nil, args...)
		if code != core.ExitOK || errOut != "" || out != wantOut {
			t.Errorf("%v: code=%d out=%q err=%q (want %q)", args, code, out, errOut, wantOut)
		}
	}
}

// init, up and probe are listed like every other command, and their usage names the program.
func TestHostCommandsAreInTheHelp(t *testing.T) {
	_, usage, _ := run(t, nil, "--help")
	for _, c := range []string{"init", "up", "probe"} {
		if !regexp.MustCompile(`(?m)^  ` + c + ` {2,}\S`).MatchString(usage) {
			t.Errorf("abacus --help does not list %s", c)
		}
		_, out, _ := run(t, nil, c, "--help")
		if !strings.HasPrefix(out, "usage: abacus "+c+" ") || strings.HasSuffix(out, "\n\n") {
			t.Errorf("%s --help: %q", c, out)
		}
	}
}

func TestCompletionScripts(t *testing.T) {
	for _, sh := range []string{"bash", "zsh", "fish"} {
		code, out, _ := run(t, nil, "completion", sh)
		if code != 0 || !strings.Contains(out, "tasks") || !strings.Contains(out, "bulk") {
			t.Errorf("%s: code=%d out=%q", sh, code, out)
		}
	}
	for _, a := range [][]string{{"completion"}, {"completion", "powershell"}} {
		if code, out, _ := run(t, nil, a...); code != 2 || out != "" {
			t.Errorf("%v: code=%d out=%q", a, code, out)
		}
	}
}

// Every grouping the board help names is accepted, and no verb usage repeats the word "tasks".
func TestTaskHelpTextMatchesWhatTheCommandsAccept(t *testing.T) {
	_, usage, _ := run(t, nil, "tasks", "board", "--help")
	m := regexp.MustCompile(`--group ([a-z|]+)`).FindStringSubmatch(usage)
	if m == nil {
		t.Fatalf("board help names no --group:\n%s", usage)
	}
	for _, g := range strings.Split(m[1], "|") {
		if _, _, errOut := run(t, nil, "tasks", "board", "--group", g); strings.Contains(errOut, "unknown grouping") {
			t.Errorf("help names --group %s but it is refused: %s", g, errOut)
		}
	}
	for _, v := range []string{"list", "show", "board", "graph", "history", "create", "update", "close", "reopen", "label", "assign", "priority", "dep", "comment", "bulk"} {
		_, out, _ := run(t, nil, "tasks", v, "--help")
		if strings.Contains(out, "tasks tasks") || !strings.HasPrefix(out, "usage: abacus tasks "+v) {
			t.Errorf("tasks %s usage line is wrong: %q", v, out)
		}
	}
}
