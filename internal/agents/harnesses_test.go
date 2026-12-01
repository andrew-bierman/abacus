package agents

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestNewHarnessProcessesAreMatchedByExactName(t *testing.T) {
	for _, c := range []struct {
		p    Proc
		want string
		weak bool
	}{
		{Proc{Name: "copilot"}, core.HarnessCopilot, true},
		{Proc{Name: "Copilot"}, "", false}, // an editor's helper app is not the command-line agent
		{Proc{Name: "copilot-language-server"}, "", false},
		{Proc{Name: "node", Args: []string{"node", "/x/@github/copilot/index.js"}}, core.HarnessCopilot, false},
		{Proc{Name: "qwen"}, core.HarnessQwen, true},
		{Proc{Name: "qwen2"}, "", false},
		{Proc{Name: "node", Args: []string{"node", "/x/@qwen-code/qwen-code/cli.js"}}, core.HarnessQwen, false},
		{Proc{Name: "grok"}, core.HarnessGrok, true},
		{Proc{Name: "grokker"}, "", false},
		{Proc{Name: "hermes"}, core.HarnessHermes, true},
		{Proc{Name: "hermesc"}, "", false},
		{Proc{Name: "gemini"}, core.HarnessGemini, false},
		{Proc{Name: "copilot", Args: []string{"copilot", "mcp"}}, "", false},
	} {
		id, weak := harnessMatch(c.p)
		if id != c.want || (id != "" && weak != c.weak) {
			t.Errorf("%+v: %q weak=%v, want %q weak=%v", c.p, id, weak, c.want, c.weak)
		}
	}
}

func TestBareNamesNeedCorroboration(t *testing.T) {
	procs := []Proc{
		{PID: 10, PPID: 1, Name: "copilot", Cwd: "/work/a"},
		{PID: 11, PPID: 1, Name: "grok", Cwd: "/work/a"},
		{PID: 12, PPID: 1, Name: "hermes", Cwd: "/work/a"},
		{PID: 13, PPID: 1, Name: "qwen", Cwd: "/work/a"},
		{PID: 14, PPID: 1, Name: "qwen", Cwd: "/work/b"},
		{PID: 15, PPID: 1, Name: "gemini", Cwd: "/work/a"},
	}
	count := func(fsys fstest.MapFS) map[string]bool {
		got, _, _ := newLocal(fsys, procs, nil, nil).Agents(t.Context())
		m := map[string]bool{}
		for _, a := range got {
			m[a.Harness+a.Cwd] = true
		}
		return m
	}
	bare := count(fstest.MapFS{})
	if len(bare) != 1 || !bare[core.HarnessGemini+"/work/a"] {
		t.Fatalf("only the distinctive name stands alone: %v", bare)
	}
	d := &fstest.MapFile{Mode: 0o755 | 1<<31}
	f := &fstest.MapFile{Data: []byte("x")}
	with := count(fstest.MapFS{
		"home/u/.copilot/session-state":         d,
		"home/u/.grok":                          d,
		"home/u/.hermes/state.db":               f,
		"home/u/.qwen/projects/-work-a/chats/x": f,
	})
	for _, k := range []string{core.HarnessCopilot + "/work/a", core.HarnessGrok + "/work/a", core.HarnessHermes + "/work/a", core.HarnessQwen + "/work/a"} {
		if !with[k] {
			t.Errorf("%s not listed with its state folder present: %v", k, with)
		}
	}
	if with[core.HarnessQwen+"/work/b"] {
		t.Error("Qwen's folder is per directory: /work/b has none")
	}
	// a directory standing in for Hermes's database, or a file for Copilot's folder, is not evidence
	odd := count(fstest.MapFS{"home/u/.hermes/state.db/x": f, "home/u/.copilot/session-state": f})
	if odd[core.HarnessHermes+"/work/a"] || odd[core.HarnessCopilot+"/work/a"] {
		t.Fatalf("wrong file kinds vouched: %v", odd)
	}
}

// Every harness id has a title, a process rule and a row in docs/agents.md, and the docs table names no other.
func TestHarnessListAgreesWithTitlesRulesAndDocs(t *testing.T) {
	rules := map[string]bool{}
	for _, r := range harnessRules {
		rules[r.id] = true
	}
	doc, err := os.ReadFile("../../docs/agents.md")
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]bool{}
	_, section, _ := strings.Cut(string(doc), "### Harness support")
	section, _, _ = strings.Cut(section, "###")
	for _, ln := range strings.Split(section, "\n") {
		if strings.HasPrefix(ln, "| `") {
			rows[strings.Trim(strings.SplitN(ln, "|", 3)[1], " `")] = true
		}
	}
	for _, id := range core.Harnesses {
		if core.HarnessTitle(id) == id && id != core.HarnessPi { // pi is written in lower case
			t.Errorf("%s has no display title", id)
		}
		if !rules[id] {
			t.Errorf("%s has no process rule", id)
		}
		if !rows[id] {
			t.Errorf("%s is missing from the docs/agents.md harness table", id)
		}
	}
	if len(rows) != len(core.Harnesses) {
		t.Errorf("the docs table has %d rows for %d harness ids", len(rows), len(core.Harnesses))
	}
	if len(rules) != len(core.Harnesses) {
		t.Errorf("%d process rules for %d harness ids", len(rules), len(core.Harnesses))
	}
}

// A package path matches on a path boundary: another package whose name starts with the same text (an editor's
// language server, an SDK) is not the agent, and a strong (package) match skips corroboration.
func TestPackagePathsMatchOnABoundary(t *testing.T) {
	node := func(arg string) Proc { return Proc{Name: "node", Args: []string{"node", arg}} }
	for _, c := range []struct {
		arg  string
		want string
	}{
		{"/x/node_modules/@github/copilot/index.js", core.HarnessCopilot},
		{"/x/node_modules/@github/copilot", core.HarnessCopilot},
		{`C:\npm\node_modules\@github\copilot\index.js`, core.HarnessCopilot},
		{"/x/node_modules/@github/copilot-language-server/dist/language-server.js", ""},
		{"/x/node_modules/@github/copilot-sdk/dist/index.js", ""},
		{"/x/node_modules/@github/copilot-cli/bin.js", ""},
		{"/x/@github/copilotx/a.js", ""},
		{"/x/node_modules/@qwen-code/qwen-code/cli.js", core.HarnessQwen},
		{"/x/node_modules/@qwen-code/qwen-code-sdk/dist/index.js", ""},
		{"/x/node_modules/@qwen-code/qwen-code-core/index.js", ""},
		{"/x/node_modules/@openai/codex/bin/codex.js", core.HarnessCodex},
		{"/x/node_modules/@openai/codex-sdk/index.js", ""},
		{"/x/node_modules/@anthropic-ai/claude-code/cli.js", core.HarnessClaude},
		{"/x/node_modules/@anthropic-ai/claude-code-router/cli.js", ""},
		{"/x/lib/python3/site-packages/aider/main.py", core.HarnessAider},
		{"/x/site-packages/notaider-chat/x.py", ""},
	} {
		if got := harnessOf(node(c.arg)); got != c.want {
			t.Errorf("%s: %q want %q", c.arg, got, c.want)
		}
	}
	if _, weak := harnessMatch(node("/x/@github/copilot/index.js")); weak {
		t.Error("a package path is a strong match")
	}
}

// Hermes Agent installs as a Python console script: the process is python, the script is the second argument.
func TestHermesRunsAsAPythonConsoleScript(t *testing.T) {
	py := func(name string, args ...string) Proc { return Proc{Name: name, Args: append([]string{name}, args...)} }
	for _, c := range []struct {
		p    Proc
		want string
	}{
		{py("python", "/venv/bin/hermes", "chat"), core.HarnessHermes},
		{py("python3", "/venv/bin/hermes"), core.HarnessHermes},
		{py("python3.11", "/venv/bin/hermes"), core.HarnessHermes},
		{py("Python", "-u", "/venv/bin/hermes"), core.HarnessHermes},
		{py("python3.12", "/venv/bin/hermes.exe"), core.HarnessHermes},
		{py("python3", "/venv/bin/hermesc"), ""},
		{py("python3", "/venv/bin/pip", "install", "hermes"), ""},
		{py("python3", "-m", "http.server", "hermes"), ""},
		{py("python3", "/venv/bin/hermes", "mcp"), ""}, // a helper mode
		{py("python3x", "/venv/bin/hermes"), ""},
		{py("python", "script.py", "/venv/bin/hermes"), ""}, // only the script itself counts
	} {
		if got := harnessOf(c.p); got != c.want {
			t.Errorf("%+v: %q want %q", c.p, got, c.want)
		}
	}
	// still weak: it is listed only with Hermes's state database present
	if _, weak := harnessMatch(py("python3", "/venv/bin/hermes")); !weak {
		t.Error("a bare script name is weak")
	}
}

// One harness with many session files cannot use up the read budget of the others.
func TestHarnessesHaveTheirOwnReadBudgets(t *testing.T) {
	fsys := fstest.MapFS{
		"home/u/.qwen/projects/-work-q/chats/q.jsonl": file(fixture(t, "qwen-session.jsonl"), time.Minute),
		"home/u/.gemini/tmp/g/chats/session-a.jsonl":  file(fixture(t, "gemini-session.jsonl"), time.Minute),
		"home/u/.gemini/projects.json":                file(`{"projects":{"/work/g":"g"}}`, time.Minute),
	}
	procs := []Proc{
		{PID: 1000, PPID: 1, Name: "qwen", Cwd: "/work/q", StartUnix: now.Add(-time.Hour).Unix()},
		{PID: 1001, PPID: 1, Name: "gemini", Cwd: "/work/g", StartUnix: now.Add(-time.Hour).Unix()},
	}
	for i := 0; i < 12; i++ { // 12 Claude directories x 8 files: past the 64-file ceiling on their own
		cwd := fmt.Sprintf("/work/c%d", i)
		procs = append(procs, Proc{PID: 10 + i, PPID: 1, Name: "claude", Cwd: cwd, StartUnix: now.Add(-time.Hour).Unix()})
		for j := 0; j < 8; j++ {
			fsys[fmt.Sprintf("home/u/.claude/projects/%s/f%d.jsonl", encodeClaudeDir(cwd), j)] = file(fixture(t, "claude-done.jsonl"), time.Minute)
		}
	}
	l := newLocal(fsys, procs, nil, nil)
	got, _, _ := l.Agents(t.Context())
	if l.last.sessionFiles < maxFilesParsed {
		t.Fatalf("the fixture did not reach the ceiling: %d", l.last.sessionFiles)
	}
	if byPID(got, 1000).SessionID == "" || byPID(got, 1001).SessionID == "" {
		t.Fatalf("starved: qwen %+v gemini %+v", byPID(got, 1000), byPID(got, 1001))
	}
}
