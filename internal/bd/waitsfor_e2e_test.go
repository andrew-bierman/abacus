package bd

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"slices"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/graph"
	"github.com/andrew-bierman/abacus/internal/taskview"
)

// A waits-for gate follows the spawner's children, not its status: abacus's ready set, and the one its graph
// engine counts, must be bd's at every step. Real bd in an isolated temp tracker; skips without it.
func TestRealBdWaitsForReadinessParity(t *testing.T) {
	needRealBd(t)
	home, proj := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", home+"/s")
	t.Setenv("XDG_CONFIG_HOME", home+"/c")
	t.Setenv("XDG_DATA_HOME", home+"/d")
	t.Setenv("BEADS_ACTOR", "abacus-test")
	t.Setenv("BEADS_DIR", "")
	run := func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = proj
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return out
	}
	for _, c := range [][]string{{"git", "init", "-q", "."}, {"bd", "init", "--non-interactive", "--quiet", "--skip-agents", "--skip-hooks", "--prefix=wf"}} {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Dir = proj
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("cannot set up an isolated tracker (%v): %s", err, out)
		}
	}
	mk := func(title string, more ...string) string {
		t.Helper()
		var r struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(run(append([]string{"bd", "create", title, "--json"}, more...)...), &r); err != nil || r.ID == "" {
			t.Fatalf("create %s: %v", title, err)
		}
		return r.ID
	}
	spawner := mk("spawner")
	one, two := mk("one", "--parent", spawner), mk("two", "--parent", spawner)
	all := mk("wait-all", "--waits-for", spawner)
	mk("wait-any", "--waits-for", spawner, "--waits-for-gate", "any-children")
	mk("kid-of-waiter", "--parent", all)
	mk("wait-childless", "--waits-for", mk("childless"))

	m := New(Options{Dir: proj})
	if d := m.Detect(context.Background()); d.State != core.Ready {
		t.Fatalf("detect %+v", d)
	}
	check := func(step string) {
		t.Helper()
		var listed []struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(run("bd", "--readonly", "ready", "--limit", "0", "--json"), &listed); err != nil {
			t.Fatal(err)
		}
		var want []string
		for _, l := range listed {
			want = append(want, l.ID)
		}
		slices.Sort(want)
		s, err := m.Snapshot(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		v := taskview.Build(s, s.ReadAt)
		for _, is := range s.Issues {
			if r, ok := v.Row(is.ID); ok && r.Ready {
				got = append(got, is.ID)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: abacus ready %v, bd ready %v", step, got, want)
		}
		export, err := m.Export(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		rep, err := graph.NewEngine().Analyze(context.Background(), parse(t, export))
		if err != nil || rep.TotalActionable != len(want) {
			t.Errorf("%s: the graph engine counts %d ready, bd %d (%v)", step, rep.TotalActionable, len(want), err)
		}
	}
	check("nothing closed")
	run("bd", "close", one)
	check("one child closed")
	run("bd", "close", "--force", spawner)
	check("spawner closed, a child open")
	run("bd", "close", two)
	check("every child closed")
}

func parse(t *testing.T, export []byte) []graph.Issue {
	t.Helper()
	is, err := graph.ParseIssues(bytes.NewReader(export))
	if err != nil {
		t.Fatal(err)
	}
	return is
}
