package cli

import (
	"io"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Every registered command, verb and subverb has a classification, so a new one cannot slip past demo mode.
func TestEveryRegisteredCommandIsClassified(t *testing.T) {
	var want []string
	for _, c := range topCommands {
		if !verbCommands[c] {
			want = append(want, c)
		}
	}
	for c, verbs := range map[string][]string{"tasks": taskVerbs, "board": boardVerbs, "config": configVerbs, "rex": rexVerbs, "skill": skillVerbs, "queues": queueVerbs, "addon": []string{"list", "install", "remove"}, "pack": []string{"list", "show", "install", "remove"}} {
		for _, v := range verbs {
			want = append(want, c+" "+v)
		}
	}
	for _, k := range want {
		if _, ok := effects[k]; !ok {
			t.Errorf("%q has no entry in the effects table", k)
		}
		args := strings.Fields(k)
		if _, mutates := mutation(args); mutates {
			if eff, _ := mutation(args); eff == reads {
				t.Errorf("%q: inconsistent", k)
			}
		}
	}
	for _, c := range topCommands {
		if verbCommands[c] != (c == "tasks" || c == "board" || c == "config" || c == "rex" || c == "skill" || c == "queues" || c == "addon" || c == "pack") {
			t.Errorf("verbCommands disagrees about %q", c)
		}
	}
	// the table has nothing the registry does not know
	known := map[string]bool{}
	for _, k := range want {
		known[k] = true
	}
	for k := range effects {
		if !known[k] && !verbCommands[k] {
			t.Errorf("effects has %q, which is not a registered command", k)
		}
	}
	// a verb or command nobody classified is treated as mutating
	for _, a := range [][]string{{"tasks", "newverb"}, {"newcommand"}, {"board", "newverb"}} {
		if eff, mutates := mutation(a); !mutates || eff != changes {
			t.Errorf("%v must fail closed", a)
		}
	}
}

// up reads and changes this machine, so demo mode refuses it even as a --dry-run. init is refused unless it
// is a --dry-run plan (init then refuses --tailscale and the like itself). Of the probe verbs presets and
// list answer from what is built in; test and render run the probes.
func TestHostCommandsInDemoMode(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		refused bool
	}{
		{[]string{"init"}, true},
		{[]string{"init", "--yes"}, true},
		{[]string{"init", "--dry-run"}, false},
		{[]string{"init", "--dry-run", "--json"}, false},
		{[]string{"init", "--tailscale"}, true},
		{[]string{"up"}, true},
		{[]string{"up", "--once"}, true},
		{[]string{"up", "--dry-run"}, true},
		{[]string{"probe"}, true},
		{[]string{"probe", "test", "cswap"}, true},
		{[]string{"probe", "test", "--all"}, true},
		{[]string{"probe", "newverb"}, true},
		{[]string{"probe", "render", "cswap"}, true},
		{[]string{"probe", "list"}, false},
		{[]string{"probe", "list", "--json"}, false},
		{[]string{"probe", "--json", "presets"}, true},
		{[]string{"probe", "presets"}, false},
		{[]string{"probe", "presets", "--json"}, false},
	} {
		demo := Deps{Out: io.Discard, Err: io.Discard, Getenv: func(k string) string {
			if k == envDemo {
				return "1"
			}
			return ""
		}}
		if code, refused := demoGate(demo, tc.args); refused != tc.refused || (refused && code != core.ExitFail) {
			t.Errorf("%v in demo mode: refused=%v code=%d, want refused=%v", tc.args, refused, code, tc.refused)
		}
		live := Deps{Out: io.Discard, Err: io.Discard, Getenv: func(string) string { return "" }}
		if _, refused := demoGate(live, tc.args); refused {
			t.Errorf("%v was refused outside demo mode", tc.args)
		}
	}
}

// tracker serve mutates the store (claim, close, ...), so it is not read-only.
func TestTrackerServeIsChanges(t *testing.T) {
	if eff, mutates := mutation([]string{"tracker", "serve"}); !mutates || eff != changes {
		t.Fatalf("tracker serve: eff=%v mutates=%v, want changes", eff, mutates)
	}
	if _, mutates := mutation([]string{"tracker"}); !mutates {
		t.Fatal("tracker alone must be mutating")
	}
}

// serve is long-lived: the gate lets `serve --demo` start (it reads), and the server itself refuses every
// plan and apply in demo mode (see internal/serve TestDemoModeServesReadsAndRefusesEveryWrite).
func TestServeIsClassifiedAsReads(t *testing.T) {
	if r, ok := effects["serve"]; !ok || r.effect != reads {
		t.Fatalf("serve: %+v", r)
	}
	if _, mutates := mutation([]string{"serve", "--stdio", "--demo"}); mutates {
		t.Error("the gate must not refuse serve --demo itself")
	}
}
