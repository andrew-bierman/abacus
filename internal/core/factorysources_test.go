package core

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestMergeFactorySourcesKeepsOneOfEachItem(t *testing.T) {
	base := BuildFactorySnapshot(FactoryInput{Queues: QueuesReport{Runs: []QueueRun{{Issue: "ISS-1", State: RunRunning, Machine: "bot-a"}}}})
	got := MergeFactorySources(base, []FactorySourceRead{{Name: "x", Lanes: []FactoryHostLane{{Host: "BOT-A", ActiveCount: 2, Items: []FactoryLaneItem{
		{Key: "1", Kind: "run", ID: "iss-1", State: "running", Tone: ToneOK},
		{Key: "2", Kind: "run", ID: "ISS-2", State: "running", Tone: ToneOK, URL: "javascript:alert(1)"},
	}}}}})
	if len(got.Lanes) != 1 || len(got.Lanes[0].Items) != 2 || got.Lanes[0].ActiveCount != 2 || got.TotalRuns != 2 {
		t.Fatalf("merged = %+v", got)
	}
	if u := got.Lanes[0].Items[1].URL; u != "" {
		t.Errorf("url = %q, want only http(s) kept", u)
	}
	if len(base.Lanes[0].Items) != 1 {
		t.Errorf("the input snapshot changed: %+v", base.Lanes)
	}
}

// A verb the adapter says it lacks is left out; one that is broken is an error.
func TestReadFactorySourceTellsUnclaimedFromBroken(t *testing.T) {
	const lanesOnly = `case "$1" in
version) echo '{"version":"1","api_version":1,"capabilities":{"lanes":true}}' ;;
lanes) echo '{"schema_version":1,"lanes":[{"host":"a","items":[]}]}' ;;
*) exit 2 ;;
esac`
	r := ReadFactorySource(context.Background(), FactorySource{Name: "x", Command: []string{writeFakeAdapter(t, lanesOnly)}})
	if r.Err != nil || len(r.Lanes) != 1 {
		t.Errorf("unclaimed attention: %+v", r)
	}
	r = ReadFactorySource(context.Background(), FactorySource{Name: "x", Command: []string{writeFakeAdapter(t, "echo broken >&2; exit 1")}})
	if r.Err == nil {
		t.Error("a broken adapter read as empty")
	}
}

// A since or a blocker used to be written to a nil map.
func TestFactoryInputFromAdapterCarriesSinceAndBlockers(t *testing.T) {
	in := FactoryInputFromAdapter(FactoryRunsDoc{}, FactoryQueueDoc{Queue: []FactoryQueueItem{{ID: "q", Blocked: true, Blockers: []FactoryBlocker{{ID: "b"}}}}},
		FactoryHistoryDoc{}, FactoryAttentionDoc{Attention: []FactoryAttentionItem{{Kind: "needs-input", ID: "a", Since: "2h"}}}, time.Time{})
	if in.AttentionSince["a"] != "2h" || len(in.QueueBlockers["q"]) != 1 {
		t.Fatalf("input = %+v", in)
	}
}

type inputModule struct {
	Module
	in  FactoryInput
	err error
}

func (inputModule) ID() string { return "lambe" }

func (m inputModule) FactoryInput(context.Context, time.Time) (FactoryInput, error) {
	return m.in, m.err
}

// A provider that read only a part says so, and what it did read is kept.
func TestAPartlyReadProviderIsShownAndReported(t *testing.T) {
	in := FactoryInput{Unread: "1 of 2 stores could not be read", Queues: QueuesReport{Runs: []QueueRun{{Issue: "shop-1"}}}}
	got, failed, live := ReadFactoryQueues(t.Context(), []Entry{{Module: inputModule{in: in}, Detection: Detection{State: Ready}}}, time.Now())
	if !live || len(got.Queues.Runs) != 1 || len(failed) != 1 || !failed[0].Partial {
		t.Fatalf("got %+v, %+v, %v", got, failed, live)
	}
	if a := MergeFactorySources(FactorySnapshot{}, failed).Attention; len(a) != 1 || a[0].Kind != FactorySourceError || !strings.Contains(a[0].Reason, "could not read all of") {
		t.Errorf("attention = %+v", a)
	}
}

// One machine is one lane, whatever its feeds call it, and a session is counted once.
func TestThisMachineIsOneLaneAndASessionCountsOnce(t *testing.T) {
	in := FactoryInput{
		LocalNames: []string{"Shed"},
		Queues:     QueuesReport{Runs: []QueueRun{{Issue: "T-1", State: RunRunning, Machine: "shed"}, {Issue: "T-2", State: RunRunning, Machine: "barn"}}},
		HostSpend:  map[string]string{"shed": "$1"},
		Agents: AgentsReport{Agents: []Agent{
			{ID: "a1", Harness: HarnessClaude, State: AgentWaiting, OuterSession: "s1"},
			{ID: "a2", Harness: HarnessClaude, State: AgentRunning},
			{ID: "a3", Harness: HarnessClaude, State: AgentRunning, OuterSession: "gone"},
		}},
	}
	got := FactoryView(in, []FactorySourceRead{{Name: "omnigent", Lanes: []FactoryHostLane{{Host: "local", ActiveCount: 1, Items: []FactoryLaneItem{{Kind: "session", ID: "s1", State: "running", Tone: ToneOK}}}}}})
	lanes := map[string][]string{}
	for _, l := range got.Lanes {
		for _, it := range l.Items {
			lanes[l.Host] = append(lanes[l.Host], it.Kind)
			if it.Host != l.Host {
				t.Errorf("%s is listed under %s and says %s", it.ID, l.Host, it.Host)
			}
		}
	}
	if len(lanes) != 2 || len(lanes["local"]) != 4 || len(lanes["barn"]) != 1 {
		t.Errorf("lanes = %v", lanes)
	}
	// The session waits nowhere: its own program says it is working.
	if got.TotalAgents != 2 || got.NeedsYouCount != 0 {
		t.Errorf("agents = %d, needs you = %d: %+v", got.TotalAgents, got.NeedsYouCount, got.Attention)
	}
	for _, l := range got.Lanes {
		if l.Host == "local" && l.SpendSummary != "$1" {
			t.Errorf("spend = %q", l.SpendSummary)
		}
	}
	if in.Queues.Runs[0].Machine != "shed" || len(in.Agents.Agents) != 3 {
		t.Error("the input changed")
	}
}
