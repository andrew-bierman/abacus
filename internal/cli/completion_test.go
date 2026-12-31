package cli

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// completionFor runs `abacus completion SHELL` with a Build that fails the test: completion reads no provider.
func completionFor(t *testing.T, shell string) string {
	t.Helper()
	var out, errOut bytes.Buffer
	code := Run([]string{"completion", shell}, Deps{
		Out: &out, Err: &errOut, Version: "test",
		Build: func(Options) *core.Registry {
			t.Errorf("completion %s built providers", shell)
			return core.NewRegistry()
		},
	})
	if code != core.ExitOK || errOut.Len() != 0 || out.Len() == 0 {
		t.Fatalf("completion %s: code=%d out=%d bytes err=%q", shell, code, out.Len(), errOut.String())
	}
	return out.String()
}

// helpFor is the help of a command or verb, as a person sees it.
func helpFor(t *testing.T, path string) string {
	t.Helper()
	var out, errOut bytes.Buffer
	if code := Run(append(strings.Fields(path), "--help"), Deps{Out: &out, Err: &errOut, Version: "test"}); code != core.ExitOK || errOut.Len() != 0 {
		t.Fatalf("%s --help: code=%d err=%q", path, code, errOut.String())
	}
	return out.String()
}

// dispatched are the commands dispatch has a case for, read from its source.
func dispatched(t *testing.T) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "cli.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name.Name != "dispatch" {
			continue
		}
		for _, st := range fn.Body.List {
			sw, ok := st.(*ast.SwitchStmt)
			if !ok {
				continue
			}
			for _, c := range sw.Body.List {
				for _, e := range c.(*ast.CaseClause).List {
					if lit, ok := e.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						name, err := strconv.Unquote(lit.Value)
						if err != nil {
							t.Fatal(err)
						}
						out = append(out, name)
					}
				}
			}
		}
	}
	if len(out) < 20 {
		t.Fatalf("found only %v in dispatch", out)
	}
	return out
}

// scriptKnows reports whether a script has an entry for the node, and with a flag, whether that entry offers it.
func scriptKnows(shell, script, path, flag string) bool {
	for _, line := range strings.Split(script, "\n") {
		if shell == "fish" {
			if strings.Contains(line, `'__abacus_is "`+path+`"`) && (flag == "" || strings.Contains(line+" ", " -l "+flag+" ")) {
				return true
			}
			continue
		}
		if rest, ok := strings.CutPrefix(line, `    "`+path+`") cands=`); ok {
			return flag == "" || slices.Contains(strings.FieldsFunc(rest, func(r rune) bool { return r == ' ' || r == '"' || r == '=' }), "--"+flag)
		}
	}
	return false
}

// A command that runs is in the help, in completion's list and in every script; nothing else is.
func TestEveryDispatchedCommandIsInHelpAndCompletion(t *testing.T) {
	cmds := dispatched(t)
	usage := usageText()
	scripts := map[string]string{}
	for _, sh := range completionShells {
		scripts[sh] = completionFor(t, sh)
		if !strings.Contains(scripts[sh], topWords()) {
			t.Errorf("%s: the first word is not completed from the command list", sh)
		}
	}
	for _, c := range cmds {
		if !regexp.MustCompile(`(?m)^  ` + c + ` {2,}\S`).MatchString(usage) {
			t.Errorf("abacus --help does not list %s", c)
		}
		if !slices.Contains(topCommands, c) {
			t.Errorf("topCommands does not have %s", c)
		}
		for sh, script := range scripts {
			if !scriptKnows(sh, script, c, "") {
				t.Errorf("%s: no entry for %s", sh, c)
			}
		}
	}
	for _, c := range topCommands {
		if c != "help" && !slices.Contains(cmds, c) {
			t.Errorf("topCommands has %s, which dispatch does not run", c)
		}
	}
}

// Every flag the help of a command or verb documents is offered there, in every shell.
func TestEveryDocumentedFlagIsCompleted(t *testing.T) {
	listed := regexp.MustCompile(`(?m)^  --([a-z][a-z-]*)`) // generated help: one line per flag
	named := regexp.MustCompile(`--([a-z][a-z-]*)`)
	scripts := map[string]string{}
	for _, sh := range completionShells {
		scripts[sh] = completionFor(t, sh)
	}
	for _, n := range completionNodes() {
		cmd, verb, _ := strings.Cut(n.path, " ")
		_, own := subHelp[n.path]
		if verb != "" && !own {
			continue // its help is the command's, checked with the command
		}
		if cmd == "help" {
			continue // `help --help` is the whole usage, which names other commands' flags
		}
		help, re := helpFor(t, n.path), named
		if !own {
			re = listed
		}
		// a command's own text also covers its verbs, so a flag may belong to any of them
		paths := []string{n.path}
		if verb == "" {
			for _, v := range completionVerbs(cmd) {
				paths = append(paths, cmd+" "+v)
			}
		}
		for _, m := range re.FindAllStringSubmatch(help, -1) {
			if cmd == "tool" && m[1] == "dry-run" {
				continue // the text says there is no --dry-run
			}
			for sh, script := range scripts {
				if !slices.ContainsFunc(paths, func(p string) bool { return scriptKnows(sh, script, p, m[1]) }) {
					t.Errorf("%s: %s documents --%s, which is not completed", sh, n.path, m[1])
				}
			}
		}
	}
}

// Asking a command for its flags reaches its parser and stops there: a verb that starts to need another word
// before its flags, or one that builds providers first, shows up here.
func TestCompletionReadsEveryFlagSetAndNothingElse(t *testing.T) {
	flagless := []string{"completion", "help", "licenses", "rex", "probe", "skill", "skill show", "skill path", "addon", "pack", "pack list", "pack show", "pack install", "pack remove"}
	for _, n := range completionNodes() {
		cmd, verb, _ := strings.Cut(n.path, " ")
		if slices.Contains(flagless, n.path) || (cmd == "tool" && verb != "list") {
			continue
		}
		if parserFlags(cmd, verb) == nil {
			t.Errorf("%s: its flags were not found", n.path)
		}
		args := append(strings.Fields(n.path), "--help")
		if captureFlags(args...).built {
			t.Errorf("%v built providers", args)
		}
	}
}

// Flags are offered where they are taken, not where another command's help happens to name them.
func TestCompletionFlagsBelongToTheirCommand(t *testing.T) {
	for _, tc := range []struct {
		path, flag string
		want       bool
	}{
		{"init", "tailscale", true},
		{"up", "once", true},
		{"probe test", "all", true},
		{"probe presets", "all", false},
		{"tasks export", "format", true},
		{"tasks list", "format", false},
		{"tasks update", "status", true},
		{"tasks close", "title", false},
		{"board post", "text", true},
		{"board", "text", false},
		{"agents", "dry-run", false}, // only named in the text of --demo
		{"tool bd", "project", true},
		{"tool", "project", false},
		{"tool bd", "dry-run", false},
		{"skill install", "yes", true},
		{"skill show", "yes", false},
	} {
		for _, sh := range completionShells {
			if got := scriptKnows(sh, completionFor(t, sh), tc.path, tc.flag); got != tc.want {
				t.Errorf("%s: %s --%s offered = %v, want %v", sh, tc.path, tc.flag, got, tc.want)
			}
		}
	}
	// --project picks the file in config, and names a project everywhere else
	for path, value := range map[string]bool{"config set": false, "tasks list": true} {
		cmd, verb, _ := strings.Cut(path, " ")
		if !slices.Contains(completionFlags(cmd, verb), compFlag{"project", value}) {
			t.Errorf("%s --project: takes a value should be %v", path, value)
		}
	}
}

func TestCompletionOffersVerbsAndValues(t *testing.T) {
	verbs := map[string][]string{
		"tasks": taskVerbs, "board": boardVerbs, "queues": queueVerbs, "config": configVerbs, "rex": rexVerbs, "skill": skillVerbs, "probe": probeVerbs,
		"completion": completionShells, "help": topCommands,
		"config get": core.ConfigKeys, "config set": core.ConfigKeys, "config unset": core.ConfigKeys,
	}
	values := flagValues()
	for name, list := range values {
		if len(list) == 0 || !slices.IsSorted(list) {
			t.Errorf("--%s: values %v", name, list)
		}
	}
	for _, sh := range completionShells {
		script := completionFor(t, sh)
		if script != completionFor(t, sh) {
			t.Errorf("%s: the script differs from run to run", sh)
		}
		for path, words := range verbs {
			want := `    "` + path + `") cands="` + strings.Join(sorted(words), " ") + `" `
			if sh == "fish" {
				want = `'__abacus_is "` + path + `" ` + strconv.Itoa(len(strings.Fields(path))+1) + `' -a '` + strings.Join(sorted(words), " ") + `'`
			}
			if !strings.Contains(script, want) {
				t.Errorf("%s: %s is not completed with %v", sh, path, words)
			}
		}
		for name, list := range values {
			want := map[string]string{
				"bash": "--" + name + `) COMPREPLY=($(compgen -W "` + strings.Join(list, " ") + `"`,
				"zsh":  "--" + name + ") compadd -- " + strings.Join(list, " ") + " ;;",
				"fish": "-l " + name + " -x -a '" + strings.Join(list, " ") + "'",
			}[sh]
			if !strings.Contains(script, want) {
				t.Errorf("%s: --%s is not completed with %v", sh, name, list)
			}
		}
	}
}

func TestCompletionOfAnUnknownShell(t *testing.T) {
	for _, args := range [][]string{{"completion"}, {"completion", "powershell"}, {"completion", "bash", "zsh"}} {
		var out, errOut bytes.Buffer
		if code := Run(args, Deps{Out: &out, Err: &errOut, Version: "test"}); code != core.ExitUsage || out.Len() != 0 || errOut.Len() == 0 {
			t.Errorf("%v: code=%d out=%q err=%q", args, code, out.String(), errOut.String())
		}
	}
}

// Each script parses in its own shell. A shell that is not installed is skipped.
func TestCompletionScriptsParse(t *testing.T) {
	for _, sh := range completionShells {
		t.Run(sh, func(t *testing.T) {
			bin, err := exec.LookPath(sh)
			if err != nil {
				t.Skipf("%s is not installed", sh)
			}
			// A mise shim (fish on this machine) needs its global config
			// from the real HOME; under testhome isolation it reports no
			// version set. Skip shells that cannot even start, rather
			// than fail on the shim's config lookup.
			if err := exec.Command(bin, "--version").Run(); err != nil {
				t.Skipf("%s is not runnable under the isolated HOME: %v", sh, err)
			}
			file := filepath.Join(t.TempDir(), "abacus."+sh)
			if err := os.WriteFile(file, []byte(completionFor(t, sh)), 0o600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(bin, "-n", file).CombinedOutput(); err != nil {
				t.Errorf("%s -n: %v\n%s", sh, err, out)
			}
		})
	}
}

// The bash script, driven the way bash drives it: the words of the line, the last one under the cursor.
func TestBashCompletionAnswers(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	file := filepath.Join(t.TempDir(), "abacus.bash")
	if err := os.WriteFile(file, []byte(completionFor(t, "bash")), 0o600); err != nil {
		t.Fatal(err)
	}
	const drive = `source "$1"; shift; COMP_WORDS=("$@"); COMP_CWORD=$(($# - 1)); _abacus; echo "${COMPREPLY[*]}"`
	for _, tc := range []struct {
		line []string
		want string
	}{
		{[]string{"abacus", "pro"}, "probe"},
		{[]string{"abacus", "--v"}, "--version"},
		{[]string{"abacus", "tasks", "bu"}, "bulk"},
		{[]string{"abacus", "board", ""}, "post reply"},
		{[]string{"abacus", "completion", ""}, "bash fish zsh"},
		{[]string{"abacus", "help", "lic"}, "licenses"},
		{[]string{"abacus", "tasks", "export", "--form"}, "--format"},
		{[]string{"abacus", "tasks", "export", "--format", ""}, "csv json markdown"},
		{[]string{"abacus", "monitor", "--theme", "m"}, "mono"},
		{[]string{"abacus", "config", "set", "update_c"}, "update_check"},
		{[]string{"abacus", "config", "set", "actor", ""}, ""},
		{[]string{"abacus", "tasks", "create", "--title", "--"}, ""}, // a title is free text
		{[]string{"abacus", "tool", "bd", "--pro"}, "--project"},
		{[]string{"abacus", "tool", "bd", "list", "--pro"}, ""}, // now the flags are bd's
		{[]string{"abacus", "nonsense", "--"}, ""},
	} {
		out, err := exec.Command(bash, append([]string{"--norc", "-c", drive, "bash", file}, tc.line...)...).CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != tc.want {
			t.Errorf("%q: %q (%v), want %q", tc.line, strings.TrimSpace(string(out)), err, tc.want)
		}
	}
}
