package agents

import (
	"os"
	"strings"
	"testing"
	"testing/fstest"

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
