package core_test

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

const approvedSHA = "0123456789abcdef0123456789abcdef01234567"

func homeInput() core.HomeInput {
	now := time.Date(2026, 5, 4, 15, 0, 0, 0, time.UTC)
	return core.HomeInput{Now: now, HomeDir: "/home/demo", Factory: core.FactoryInput{
		Queues: core.QueuesReport{
			Header: core.Header{State: core.Connected},
			Runs: []core.QueueRun{
				{Issue: "shop-1", Title: "✨ Add a wish list", Repo: "shop", State: core.RunRunning, Phase: "review"},
				{Issue: "shop-2", Title: "Queued one", Repo: "shop", State: core.RunPending},
			},
			Queue: []core.QueueItem{{ID: "shop-2"}, {ID: "shop-9", Blocked: true}},
			Attention: []core.Attention{
				{Issue: "shop-3", Title: "Small split", Repo: "shop", Reason: "split this: two parts", Parts: []string{"one", "two"}},
				{Issue: "api-4", Title: "Approved one", Repo: "api", Reason: "stopped", Detail: "approved, ready to merge: https://github.com/demo/api/pull/12 at " + approvedSHA},
				{Issue: "shop-5", Title: "Blocks the rest", Repo: "shop", Reason: "split this: three parts", Parts: []string{"a", "b", "c"}},
				{Issue: "api-6", Title: "Kept failing", Repo: "api", Reason: "attempt cap reached"},
			},
		},
		QueueBlockers: map[string][]string{"shop-9": {"shop-5"}},
		Agents: core.AgentsReport{Agents: []core.Agent{
			{ID: "claude-code:1", Name: "Plan the week", Task: "ok do it", Harness: core.HarnessClaude, Cwd: "/home/demo", State: core.AgentIdle,
				Background: []core.Subagent{{Name: "Fix the login page", Started: "2026-05-04T14:20:00Z", LastActivity: "2026-05-04T14:59:00Z"}, {Name: "Write the docs"}}},
			{ID: "claude-code:2", Task: "typed words", Harness: core.HarnessClaude, Cwd: "/home/demo/shop", State: core.AgentWaiting, Source: core.EvidenceMonitor},
		}},
	}}
}

func titles(ns []core.HomeNeed) []string {
	var out []string
	for _, n := range ns {
		out = append(out, n.Title)
	}
	return out
}

func TestHomePutsWhatBlocksTheMostFirst(t *testing.T) {
	h := core.BuildHome(homeInput())
	want := []string{"Blocks the rest", "Approved one", "Kept failing", "Small split"}
	if got := titles(h.Needs); !slices.Equal(got, want) {
		t.Fatalf("needs = %q, want %q", got, want)
	}
	n := h.Needs[1]
	if n.Act != core.HomeMerge || n.Pull == nil || n.Pull.Slug() != "demo/api" || n.Pull.Number != 12 || n.Pull.SHA != approvedSHA || n.Why != "Approved. Merge #12" {
		t.Errorf("approved = %+v", n)
	}
	if n := h.Needs[3]; n.Act != core.HomeSplit || n.Why != "Too big. Split into 2 tasks?" {
		t.Errorf("split = %+v", n)
	}
	if h.Queued != 1 {
		t.Errorf("queued = %d, want the unblocked one", h.Queued)
	}
}

// A merged or closed pull request needs nobody; one that moved after its approval may not be merged from here.
func TestHomeFollowsThePullRequestBehindAnApproval(t *testing.T) {
	in := homeInput()
	url := "https://github.com/demo/api/pull/12"
	has := func() *core.HomeNeed {
		for _, n := range core.BuildHome(in).Needs {
			if n.ID == "api-4" {
				return &n
			}
		}
		return nil
	}
	in.Pulls = map[string]core.PullState{url: {Head: approvedSHA}}
	if n := has(); n == nil || n.Act != core.HomeMerge {
		t.Errorf("unchanged: %+v", n)
	}
	in.Pulls[url] = core.PullState{Head: "ffff" + approvedSHA[4:]}
	if n := has(); n == nil || n.Act != core.HomeOpen || !strings.Contains(n.Why, "Changed after approval") {
		t.Errorf("changed: %+v", n)
	}
	for _, st := range []core.PullState{{Merged: true}, {Closed: true}} {
		in.Pulls[url] = st
		if n := has(); n != nil {
			t.Errorf("%+v still needs a person: %+v", st, n)
		}
	}
	in.Pulls = nil
	in.Merged = []core.MergedPull{{PullRef: core.PullRef{Owner: "demo", Repo: "api", Number: 12}}}
	if n := has(); n != nil {
		t.Errorf("merged today, yet: %+v", n)
	}
}

func TestHomeShowsBackgroundAgentsUnderTheirSession(t *testing.T) {
	h := core.BuildHome(homeInput())
	var got []string
	for _, w := range h.Working {
		got = append(got, w.Title+"|"+w.Repo+"|"+w.Step+"|"+w.For)
	}
	want := []string{"Add a wish list|shop|review|", "Plan the week|home folder|2 agents running|", "Fix the login page|home folder|working|40m", "Write the docs|home folder|working|"}
	if !slices.Equal(got, want) {
		t.Fatalf("working = %q\nwant %q", got, want)
	}
	if n := h.WorkingCount(); n != 3 {
		t.Errorf("count = %d, want the run and the two agents", n)
	}
	// A session that only finished its turn is idle: it does not need a person.
	if len(h.Idle) != 1 || h.Idle[0].Title != "typed words" {
		t.Errorf("idle = %+v", h.Idle)
	}
}

// A session that waits for an answer is listed once, where the person is asked.
func TestHomeListsASessionWithAPromptOnce(t *testing.T) {
	in := homeInput()
	in.Sources = []core.FactorySourceRead{{Name: "omnigent",
		Lanes:     []core.FactoryHostLane{{Host: "demo", Items: []core.FactoryLaneItem{{ID: "s1", Kind: "session", Title: "Asks", State: "running", Actor: "claude"}, {ID: "s2", Kind: "session", Title: "Works", State: "running", Actor: "claude"}}}},
		Attention: []core.FactoryAttentionItem{{ID: "s1", Title: "Asks", Kind: "needs-input", Reason: "1 prompt waiting"}}}}
	h := core.BuildHome(in)
	if !slices.Contains(titles(h.Needs), "Asks") {
		t.Errorf("needs = %q", titles(h.Needs))
	}
	var work []string
	for _, w := range h.Working {
		work = append(work, w.Title)
	}
	if slices.Contains(work, "Asks") || !slices.Contains(work, "Works") {
		t.Errorf("working = %q", work)
	}
}

// The agent that works on a factory task is that run, and lends it a title when it has none.
func TestHomeListsAFactoryRunOnce(t *testing.T) {
	in := homeInput()
	in.Factory.Queues.Runs = []core.QueueRun{{Issue: "shop-1", Repo: "shop", State: core.RunRunning}, {Issue: "shop-2", Title: "Has one", Repo: "shop", State: core.RunRunning}}
	in.Factory.Agents.Agents = []core.Agent{
		{ID: "a1", Task: `Task: "Add a wish list" in the shop`, Cwd: "/home/demo/trees/shop-1", State: core.AgentRunning},
		{ID: "a2", Task: "Something else", Cwd: "/home/demo/trees/shop-2", State: core.AgentRunning},
		{ID: "a3", Task: "By hand", Cwd: "/home/demo/trees/shop-3", State: core.AgentRunning},
	}
	var got []string
	for _, w := range core.BuildHome(in).Working {
		got = append(got, w.Title)
	}
	if want := []string{"Add a wish list", "Has one", "By hand"}; !slices.Equal(got, want) {
		t.Errorf("working = %q, want %q", got, want)
	}
}

// Only an agent's own word puts it under "needs you"; a guess from its files says that it is one.
func TestHomeAsksForASessionThatSaysItWaits(t *testing.T) {
	in := homeInput()
	agent := func(id, name string, src core.AgentEvidence, waits string) core.Agent {
		return core.Agent{ID: id, Name: name, Harness: core.HarnessClaude, State: core.AgentWaiting, Source: src, WaitingFor: waits, LastActivity: "2026-05-04T14:59:00Z"}
	}
	in.Factory.Queues.Attention = nil
	may := agent("a3", "Guessed", core.EvidenceTranscript, "")
	perm := agent("a1", "Permission", core.EvidenceHook, "permission prompt")
	perm.Term = &core.TermRef{Kind: core.TermTmux, Command: "tmux switch-client -t %3"}
	outer := agent("a4", "Inside Omnigent", core.EvidenceHook, "permission prompt")
	outer.OuterSession = "s1"
	in.Factory.Agents.Agents = []core.Agent{perm, agent("a2", "Question", core.EvidenceHook, "input needed"), may, outer}
	src := core.FactorySourceRead{Name: "omnigent", Lanes: []core.FactoryHostLane{{Host: "local", Items: []core.FactoryLaneItem{{ID: "s1", Kind: "session", Title: "Inside", State: "running", URL: "https://demo.example/c/s1"}}}}}
	in.Sources = []core.FactorySourceRead{src}
	h := core.BuildHome(in)
	needs := map[string]core.HomeNeed{}
	for _, n := range h.Needs {
		needs[n.Title] = n
	}
	if n := needs["Permission"]; n.Why != "Asks for your permission" || !strings.Contains(n.Detail, "tmux switch-client -t %3") || n.Act != core.HomeNone {
		t.Errorf("permission = %+v", n)
	}
	if n := needs["Question"]; n.Why != "Asks you something" {
		t.Errorf("question = %+v", n)
	}
	if n := needs["Inside Omnigent"]; n.Act != core.HomeOpen || n.URL != "https://demo.example/c/s1" {
		t.Errorf("a prompt Omnigent did not report = %+v", n)
	}
	var work []string
	for _, w := range h.Working {
		if w.Who != "Factory" {
			work = append(work, w.Title+"|"+w.Step)
		}
	}
	if len(needs) != 3 || !slices.Equal(work, []string{"Guessed|may be waiting"}) {
		t.Errorf("needs = %q, working = %q", titles(h.Needs), work)
	}
	// Omnigent asks for the same answer: once is enough.
	in.Sources[0].Attention = []core.FactoryAttentionItem{{ID: "s1", Title: "Inside", Kind: "needs-input", Reason: "1 prompt waiting"}}
	if got := titles(core.BuildHome(in).Needs); len(got) != 3 || slices.Contains(got, "Inside Omnigent") {
		t.Errorf("needs = %q", got)
	}
}

// An agent that Omnigent started is its session: one row, with the title and page Omnigent has for it.
func TestHomeListsAnOmnigentSessionOnce(t *testing.T) {
	in := homeInput()
	in.Factory.Agents.Agents = []core.Agent{
		{ID: "claude-code:1", Harness: core.HarnessClaude, Name: "Local title", State: core.AgentRunning, OuterSession: "s1"},
		{ID: "claude-code:2", Name: "With helpers", State: core.AgentRunning, OuterSession: "s2", Background: []core.Subagent{{Name: "Helper"}}},
		{ID: "claude-code:3", Harness: core.HarnessClaude, Name: "Put away there", State: core.AgentRunning, OuterSession: "s3"},
	}
	item := func(id, title, step string) core.FactoryLaneItem {
		return core.FactoryLaneItem{ID: id, Kind: "session", Title: title, State: "idle", Step: step, Actor: "claude"}
	}
	src := core.FactorySourceRead{Name: "omnigent", Lanes: []core.FactoryHostLane{
		{Host: "local", Items: []core.FactoryLaneItem{item("s1", "First", ""), item("s2", "Second", ""), item("s3", "Third", "archived")}},
		{Host: "barn", Items: []core.FactoryLaneItem{item("s4", "Fourth", "")}},
	}}
	rows := func(h core.Home) (out []string) {
		for _, w := range append(slices.Clone(h.Working), h.Idle...) {
			if w.Who != "Factory" {
				out = append(out, w.Title+"|"+w.Who+"|"+w.Step)
			}
		}
		return out
	}
	in.Sources = []core.FactorySourceRead{src}
	// The archived one still runs here, so it is not lost.
	want := []string{"Second|claude|1 agent running", "Helper|Agent|working", "Put away there|Claude Code|working", "First|claude|idle", "Fourth|claude on barn|idle"}
	if got := rows(core.BuildHome(in)); !slices.Equal(got, want) {
		t.Errorf("rows = %q\nwant   %q", got, want)
	}
	// Omnigent could not be read: what runs here is still shown.
	in.Sources = []core.FactorySourceRead{{Name: "omnigent", Err: errors.New("HTTP 401")}}
	if got := rows(core.BuildHome(in)); len(got) != 4 || got[0] != "Local title|Claude Code|working" {
		t.Errorf("without Omnigent: %q", got)
	}
}

// A live monitor sees the same process without its title, and lists finished agents as well.
func TestMergedAgentKeepsItsTitleAndOnlyTheAgentsRunningNow(t *testing.T) {
	got := core.MergeAgents([]core.Agent{
		{Harness: core.HarnessClaude, PID: 7, SessionID: "s", Source: core.EvidenceMonitor, State: core.AgentRunning, Task: "ok do it", Subs: []core.Subagent{{Name: "Done long ago", State: "done"}, {Name: "Runs"}}},
		{Harness: core.HarnessClaude, PID: 7, SessionID: "s", Source: core.EvidenceTranscript, State: core.AgentRunning, Name: "Plan the week", Background: []core.Subagent{{Name: "Runs", Started: "2026-05-04T14:20:00Z"}}},
	})
	if len(got) != 1 || got[0].Name != "Plan the week" || len(got[0].Background) != 1 || len(got[0].Subs) != 2 {
		t.Errorf("merged = %+v", got)
	}
}

func TestHomeSaysWhatItCouldNotReadAndNeverHidesThat(t *testing.T) {
	in := homeInput()
	in.Sources = []core.FactorySourceRead{{Name: "omnigent", Err: errors.New("answered 401")}}
	in.Dismissed = map[string]bool{"unread:omnigent": true}
	in.MergedErr = errors.New("gh: not signed in")
	h := core.BuildHome(in)
	i := slices.IndexFunc(h.Needs, func(n core.HomeNeed) bool { return n.ID == "omnigent" })
	if i < 0 || h.Needs[i].Title != "abacus cannot read Omnigent" || !strings.Contains(h.Needs[i].Detail, "401") || h.Needs[i].Dismissible() {
		t.Errorf("unread source: %+v", h.Needs)
	}
	if h.DoneProblem == "" {
		t.Error("a failed GitHub read looks like a day without merges")
	}
}

func TestHomeDismissesOneOccurrence(t *testing.T) {
	in := homeInput()
	src := core.FactorySourceRead{Name: "omnigent", Attention: []core.FactoryAttentionItem{{ID: "s1", Title: "hello", Kind: "failed", Reason: "failed", Since: "2026-05-04T10:00:00Z"}}}
	in.Sources = []core.FactorySourceRead{src}
	n := core.BuildHome(in).Needs
	failed := n[slices.IndexFunc(n, func(n core.HomeNeed) bool { return n.ID == "s1" })]
	d := core.Dismissed{Path: filepath.Join(t.TempDir(), "state", "home-dismissed.json")}
	if err := d.Set(failed.Key, true, in.Now); err != nil {
		t.Fatal(err)
	}
	in.Dismissed = d.Keys()
	h := core.BuildHome(in)
	if slices.Contains(titles(h.Needs), "hello") || !slices.Contains(titles(h.Aside), "hello") {
		t.Errorf("needs %q, aside %q", titles(h.Needs), titles(h.Aside))
	}
	src.Attention[0].Since = "2026-05-04T14:00:00Z" // it failed again
	if h = core.BuildHome(in); !slices.Contains(titles(h.Needs), "hello") {
		t.Error("a new failure stayed dismissed")
	}
	if err := d.Set(failed.Key, false, in.Now); err != nil || len(d.Keys()) != 0 {
		t.Errorf("bring back: %v, %v", err, d.Keys())
	}
}

func TestSplitPartsAndPlainTitles(t *testing.T) {
	if got := core.SplitParts("split this: too big\n1. First\n\n- Second\x1b\n"); !slices.Equal(got, []string{"1. First", "- Second"}) {
		t.Errorf("parts = %q", got)
	}
	if got := core.SplitParts("stopped\nby hand"); got != nil {
		t.Errorf("not a split: %q", got)
	}
	for in, want := range map[string]string{"🐛 Fix it": "Fix it", "♻️ Tidy": "Tidy", "Plain": "Plain", "日本語": "日本語", "": ""} {
		if got := core.PlainTitle(in); got != want {
			t.Errorf("PlainTitle(%q) = %q, want %q", in, got, want)
		}
	}
}
