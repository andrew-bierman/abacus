package core

import (
	"context"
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
