package core

import "testing"

func TestMergeAdapterReadsReplacesRunItems(t *testing.T) {
	base := FactorySnapshot{
		Lanes: []FactoryHostLane{{
			Host: "nucbox", ActiveCount: 1,
			Items: []FactoryLaneItem{
				{Key: "run:nucbox:OLD", Kind: "run", ID: "OLD", Host: "nucbox", State: "running", Tone: ToneOK},
				{Key: "agent:local:A1", Kind: "agent", ID: "repo", Host: "local", State: "running", Tone: ToneOK},
			},
		}},
		Attention: []FactoryAttentionItem{
			{Kind: "needs-input", ID: "NEW", Host: "nucbox", Reason: "stale", Tone: ToneFail},
			{Kind: "quota", ID: "claude", Host: "local", Reason: "quota 95%+", Tone: ToneWarn},
		},
	}
	lanes := FactoryLanesDoc{SchemaVersion: 1, Lanes: []FactoryHostLane{{
		Host: "nucbox", ActiveCount: 1,
		Items: []FactoryLaneItem{
			{Key: "run:nucbox:NEW", Kind: "run", ID: "NEW", Host: "nucbox", State: "running", Tone: ToneOK},
		},
	}}}
	attn := FactoryAttentionDoc{SchemaVersion: 1, Attention: []FactoryAttentionItem{
		{Kind: "needs-input", ID: "NEW", Host: "nucbox", Reason: "needs input", Tone: ToneFail},
	}}
	got := MergeAdapterReads(base, lanes, attn)
	if len(got.Lanes) != 1 {
		t.Fatalf("lanes = %+v", got.Lanes)
	}
	for _, it := range got.Lanes[0].Items {
		if it.ID == "OLD" {
			t.Fatalf("stale run item kept: %+v", got.Lanes[0].Items)
		}
	}
	if len(got.Lanes[0].Items) != 2 {
		t.Fatalf("items = %+v, want adapter run + kept agent", got.Lanes[0].Items)
	}
	if got.Lanes[0].ActiveCount != 2 {
		t.Fatalf("active = %d, want 2", got.Lanes[0].ActiveCount)
	}
	if len(got.Attention) != 2 {
		t.Fatalf("attention = %+v, want quota kept + adapter needs-input", got.Attention)
	}
	if got.NeedsYouCount != 2 || got.TotalRuns != 1 || got.TotalAgents != 1 {
		t.Fatalf("counts = %+v", got)
	}
}
