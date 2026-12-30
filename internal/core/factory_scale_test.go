package core

import (
	"fmt"
	"testing"
)

func laneFor(t *testing.T, snap FactorySnapshot, host string) FactoryHostLane {
	t.Helper()
	for _, l := range snap.Lanes {
		if l.Host == host {
			return l
		}
	}
	t.Fatalf("no lane %q in %+v", host, snap.Lanes)
	return FactoryHostLane{}
}

func TestFactoryRunTransition(t *testing.T) {
	for _, tc := range []struct {
		state    RunState
		phase    string
		from, to string
	}{
		{RunRunning, "pr", "In progress", "PR"},
		{RunRunning, "pr-review", "In progress", "PR"},
		{RunRunning, "Open PR", "In progress", "PR"},
		{RunRunning, "pr#12", "In progress", "PR"},
		{RunRunning, "pr12", "In progress", "PR"},
		{RunRunning, "code_review", "In progress", "PR"},
		{RunRunning, "automerge", "In progress", "PR"},
		// Words that only contain the letters: the run has no pull request yet.
		{RunRunning, "prepare", "Backlog", "In progress"},
		{RunRunning, "in_progress", "Backlog", "In progress"},
		{RunRunning, "reproduce", "Backlog", "In progress"},
		{RunRunning, "approval", "Backlog", "In progress"},
		{RunRunning, "deploy-preview", "Backlog", "In progress"},
		{RunPending, "preflight", "Backlog", "Queued"},
		// A run that ended is not in progress, whatever phase it ended in.
		{RunSettled, "gating", "In progress", "Merged/Done"},
		{RunSettled, "merge", "In progress", "Merged/Done"},
		{RunCanceled, "review", "In progress", "Canceled"},
		{RunFailed, "review", "In progress", "Failed"},
	} {
		if from, to := runTransition(QueueRun{State: tc.state, Phase: tc.phase}); from != tc.from || to != tc.to {
			t.Errorf("%s/%q: %s -> %s, want %s -> %s", tc.state, tc.phase, from, to, tc.from, tc.to)
		}
	}
}

func TestFactoryEndedRunsAreNotActive(t *testing.T) {
	snap := BuildFactorySnapshot(FactoryInput{Queues: QueuesReport{Runs: []QueueRun{
		{Issue: "a", State: RunRunning, Machine: "h"},
		{Issue: "b", State: RunSettled, Machine: "h"},
		{Issue: "c", State: RunCanceled, Machine: "h"},
		{Issue: "d", State: RunPending, Machine: "h"},
	}}})
	if l := laneFor(t, snap, "h"); l.ActiveCount != 2 || l.BlockedCount != 0 || len(l.Items) != 4 {
		t.Fatalf("active=%d blocked=%d items=%d, want 2, 0 and 4", l.ActiveCount, l.BlockedCount, len(l.Items))
	}
}

// Two agents waiting in one repository each need an answer.
func TestFactoryKeepsEveryWaitingAgentOfARepo(t *testing.T) {
	snap := BuildFactorySnapshot(FactoryInput{Agents: AgentsReport{Agents: []Agent{
		{ID: "ag-1", Repo: "hare", State: AgentWaiting, Task: "confirm migration"},
		{ID: "ag-2", Repo: "hare", State: AgentWaiting, Task: "pick a name"},
		{ID: "ag-2", Repo: "hare", State: AgentWaiting, Task: "pick a name"}, // the same agent seen twice
	}}})
	if snap.NeedsYouCount != 2 {
		t.Fatalf("NeedsYouCount = %d, want 2: %+v", snap.NeedsYouCount, snap.Attention)
	}
}

// A run that names only its ssh host is in that host's lane, so its alert and event must say so too:
// `factory --host` filters all three by host.
func TestFactoryRunHostFallsBackToSSHHostEverywhere(t *testing.T) {
	o := Origin{SSHHost: "nucbox"}
	snap := BuildFactorySnapshot(FactoryInput{Queues: QueuesReport{
		Runs:  []QueueRun{{Issue: "a", State: RunFailed, Origin: o}},
		Queue: []QueueItem{{ID: "q", Blocked: true, Origin: o}},
	}})
	laneFor(t, snap, "nucbox")
	if len(snap.Attention) != 2 || len(snap.Events) != 2 {
		t.Fatalf("got %d alerts and %d events, want 2 and 2", len(snap.Attention), len(snap.Events))
	}
	for _, a := range snap.Attention {
		if a.Host != "nucbox" {
			t.Errorf("alert %s host = %q, want nucbox", a.ID, a.Host)
		}
	}
	for _, e := range snap.Events {
		if e.Host != "nucbox" {
			t.Errorf("event %s host = %q, want nucbox", e.ID, e.Host)
		}
	}
}

// The order of a lane may not depend on the order the feeds answered in.
func TestFactoryLaneOrderIgnoresInputOrder(t *testing.T) {
	agents := []Agent{{ID: "1", Repo: "m", State: AgentRunning}, {ID: "2", Repo: "b", State: AgentRunning}}
	tasks := []TaskIssue{{ID: "z", Status: "in_progress"}, {ID: "a", Status: "in_progress"}, {ID: "n", Status: "blocked"}}
	runs := []QueueRun{{Issue: "x", State: RunRunning}, {Issue: "c", State: RunRunning}, {Issue: "y", State: RunRunning, Stalled: true}}
	got := func() (ids string) {
		for _, it := range laneFor(t, BuildFactorySnapshot(FactoryInput{
			Queues: QueuesReport{Runs: runs}, Agents: AgentsReport{Agents: agents}, Tasks: TaskSnapshot{Issues: tasks},
		}), "local").Items {
			ids += it.ID + " "
		}
		return ids
	}
	const want = "y c x b m a n z " // stalled, then runs, agents and tasks, each by id
	if g := got(); g != want {
		t.Errorf("order = %q, want %q", g, want)
	}
	agents[0], agents[1] = agents[1], agents[0]
	tasks[0], tasks[2] = tasks[2], tasks[0]
	runs[0], runs[1] = runs[1], runs[0]
	if g := got(); g != want {
		t.Errorf("order after shuffling = %q, want %q", g, want)
	}
}

func TestFactoryLaneKeysAreUnique(t *testing.T) {
	r := QueueRun{Issue: "a", State: RunRunning, Machine: "h"}
	other := r
	other.Instance = "two"
	l := laneFor(t, BuildFactorySnapshot(FactoryInput{Queues: QueuesReport{Runs: []QueueRun{r, other, other, r}}}), "h")
	seen := map[string]bool{}
	for _, it := range l.Items {
		if seen[it.Key] {
			t.Errorf("key %q is used twice", it.Key)
		}
		seen[it.Key] = true
	}
	if !seen["run:h:a"] || !seen["run:h:a:two"] {
		t.Errorf("keys = %v, want run:h:a and run:h:a:two among them", seen)
	}
}

func BenchmarkFactorySnapshotRuns(b *testing.B) {
	for _, n := range []int{50, 500, 5000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			in := FactoryInput{Queues: QueuesReport{Runs: make([]QueueRun, n)}}
			for i := range in.Queues.Runs {
				in.Queues.Runs[i] = QueueRun{Issue: fmt.Sprintf("ac-%05d", i), State: RunRunning, Phase: "build", Machine: "nucbox"}
			}
			b.ReportAllocs()
			for b.Loop() {
				BuildFactorySnapshot(in)
			}
		})
	}
}

func BenchmarkFactorySnapshot20kTasks(b *testing.B) {
	in := FactoryInput{Tasks: TaskSnapshot{Issues: make([]TaskIssue, 20000)}}
	st := []string{"open", "closed", "closed", "in_progress", "blocked"}
	for i := range in.Tasks.Issues {
		in.Tasks.Issues[i] = TaskIssue{ID: fmt.Sprintf("ab-%05d", i), Title: "Fix the fan-out of the host probe", Status: st[i%len(st)], Workspace: fmt.Sprintf("host-%d", i%8)}
	}
	b.ReportAllocs()
	for b.Loop() {
		BuildFactorySnapshot(in)
	}
}
