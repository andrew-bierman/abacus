package core

import (
	"strings"
	"testing"
	"time"
)

func TestBuildFactorySnapshotPrioritizesAttentionGroupsHostsAndStreamsCards(t *testing.T) {
	now := time.Date(2026, 12, 28, 23, 0, 0, 0, time.UTC)
	pct96 := 96.0
	pct42 := 42.0
	pct61 := 61.0

	snap := BuildFactorySnapshot(FactoryInput{
		Now: now,
		Queues: QueuesReport{
			Runs: []QueueRun{
				{Issue: "ac-12", State: RunRunning, Phase: "pr-review", Machine: "nucbox", Workflow: "ship"},
				{Issue: "ac-19", State: RunRunning, Phase: "build", Machine: "macmini", Stalled: true, Workflow: "ios"},
				{Issue: "ac-22", State: RunFailed, Phase: "ci", Machine: "hetzner-1", Workflow: "test"},
			},
			Attention: []Attention{
				{Issue: "ac-19", Reason: "approval required", Detail: "waiting for release signoff"},
			},
			Queue: []QueueItem{
				{ID: "ac-30", Title: "Deploy worker", Blocked: true},
				{ID: "ac-31", Title: "Docs cleanup", Blocked: false},
			},
			History: []HistoryItem{
				{Issue: "ac-10", Title: "Add probe schemas", Outcome: "completed", UpdatedAt: "2026-12-28T22:45:00Z"},
			},
		},
		RunAge:         map[string]string{"ac-12": "4m", "ac-19": "18m", "ac-22": "9m"},
		RunActor:       map[string]string{"ac-12": "claude", "ac-19": "codex"},
		AttentionSince: map[string]string{"ac-19": "12m"},
		QueueBlockers:  map[string][]string{"ac-30": {"ac-19"}},
		Agents: AgentsReport{
			Agents: []Agent{
				{ID: "ag-1", Harness: "claude", Repo: "abacus", Branch: "feat-401", State: AgentRunning, LastActivity: "2026-12-28T22:57:00Z"},
				{ID: "ag-2", Harness: "codex", Repo: "hare", Branch: "main", State: AgentWaiting, Task: "confirm migration"},
				{ID: "ag-3", Harness: "claude", Repo: "old", State: AgentStopped},
			},
			RateLimits: []RateLimit{
				{Harness: "claude", Account: "work", SourceHost: "nucbox", FiveHourPct: &pct42, SevenDayPct: &pct61, UpdatedAt: "2026-12-28T22:58:00Z"},
				{Harness: "codex", Account: "pro", SourceHost: "macmini", FiveHourPct: &pct96, UpdatedAt: "2026-12-28T22:59:00Z"},
			},
		},
	})

	if snap.TotalRuns != 3 || snap.TotalAgents != 2 {
		t.Fatalf("totals: runs=%d agents=%d, want 3 and 2 (stopped excluded)", snap.TotalRuns, snap.TotalAgents)
	}
	if snap.HostCount != 4 {
		t.Fatalf("hosts = %d, want 4 (macmini, hetzner-1, local, nucbox)", snap.HostCount)
	}
	// Stalled host (macmini) must sort first.
	if snap.Lanes[0].Host != "macmini" || snap.Lanes[0].StalledCount != 1 {
		t.Fatalf("first lane = %+v, want macmini with stalled=1", snap.Lanes[0])
	}
	// nucbox carries its quota summary.
	var nucbox *FactoryHostLane
	for i := range snap.Lanes {
		if snap.Lanes[i].Host == "nucbox" {
			nucbox = &snap.Lanes[i]
		}
	}
	if nucbox == nil || nucbox.QuotaSummary != "5h 42% 7d 61%" {
		t.Fatalf("nucbox lane = %+v, want quota summary '5h 42%% 7d 61%%'", nucbox)
	}

	// Needs You rail must prioritize needs-input before stalled/failed/blocked/quota.
	if snap.NeedsYouCount < 5 {
		t.Fatalf("attention count = %d, want >= 5: %+v", snap.NeedsYouCount, snap.Attention)
	}
	if snap.Attention[0].Kind != "needs-input" {
		t.Errorf("top attention kind = %q, want needs-input", snap.Attention[0].Kind)
	}
	hasQuotaWarn := false
	for _, a := range snap.Attention {
		if a.Kind == "quota" && strings.Contains(a.ID, "codex/pro") {
			hasQuotaWarn = true
		}
	}
	if !hasQuotaWarn {
		t.Errorf("expected 96%% codex/pro quota warning in attention rail: %+v", snap.Attention)
	}

	// Event stream includes PR transition and Merged/Done history transition.
	var sawPR, sawMerged bool
	for _, ev := range snap.Events {
		if ev.ID == "ac-12" && ev.ToStage == "PR" {
			sawPR = true
		}
		if ev.ID == "ac-10" && ev.ToStage == "Merged/Done" {
			sawMerged = true
		}
	}
	if !sawPR || !sawMerged {
		t.Errorf("events missing expected transitions (sawPR=%v sawMerged=%v): %+v", sawPR, sawMerged, snap.Events)
	}
}

func TestBuildFactorySnapshotSanitizesHostileTextAndHandlesEmpty(t *testing.T) {
	empty := BuildFactorySnapshot(FactoryInput{})
	if empty.NeedsYouCount != 0 || empty.HostCount != 0 || len(empty.Events) != 0 {
		t.Fatalf("empty input produced non-empty snapshot: %+v", empty)
	}

	snap := BuildFactorySnapshot(FactoryInput{
		Queues: QueuesReport{
			Runs: []QueueRun{{Issue: "ac-\x1b[31m1", State: RunRunning, Phase: "build\n", Machine: "host\x07"}},
		},
	})
	if len(snap.Lanes) != 1 || len(snap.Lanes[0].Items) != 1 {
		t.Fatalf("expected 1 lane item: %+v", snap.Lanes)
	}
	it := snap.Lanes[0].Items[0]
	if strings.ContainsAny(it.ID+it.Host+it.Step, "\x1b\x07\n") {
		t.Errorf("control characters leaked: %+v", it)
	}
}

func TestBuildFactorySnapshotIncludesHubTasksByHost(t *testing.T) {
	snap := BuildFactorySnapshot(FactoryInput{
		Tasks: TaskSnapshot{
			Issues: []TaskIssue{
				{ID: "ab-1", Title: "Fix fan-out", Status: "in_progress", Workspace: "nucbox", Assignee: "codex"},
				{ID: "ab-2", Title: "Blocked deploy", Status: "blocked", Workspace: "hetzner-1"},
				{ID: "ab-3", Title: "Shipped PR", Status: "closed", Workspace: "nucbox"},
				{ID: "ab-4", Title: "Queued item", Status: "open", Workspace: "macmini"},
			},
		},
	})
	if snap.HostCount != 2 {
		t.Fatalf("HostCount = %d, want 2 (hetzner-1, nucbox)", snap.HostCount)
	}
	if snap.TotalRuns != 2 {
		t.Fatalf("TotalRuns = %d, want 2", snap.TotalRuns)
	}
	if snap.NeedsYouCount != 1 || snap.Attention[0].ID != "ab-2" || snap.Attention[0].Host != "hetzner-1" {
		t.Fatalf("unexpected Attention: %+v", snap.Attention)
	}
	if len(snap.Events) != 4 {
		t.Fatalf("Events = %d, want 4", len(snap.Events))
	}
}

func TestBuildFactorySnapshotSurfacesUnreachableHosts(t *testing.T) {
	snap := BuildFactorySnapshot(FactoryInput{
		Tasks: TaskSnapshot{
			Issues: []TaskIssue{
				{ID: "ab-1", Title: "Running", Status: "in_progress", Workspace: "nucbox"},
			},
			Unread: []string{"hetzner-down", "macmini-offline"},
		},
	})
	if len(snap.OfflineHosts) != 2 || snap.OfflineHosts[0] != "hetzner-down" || snap.OfflineHosts[1] != "macmini-offline" {
		t.Fatalf("OfflineHosts = %v, want [hetzner-down macmini-offline]", snap.OfflineHosts)
	}
	if snap.HostCount != 3 {
		t.Fatalf("HostCount = %d, want 3 (1 live + 2 offline)", snap.HostCount)
	}
	if snap.NeedsYouCount != 2 {
		t.Fatalf("NeedsYouCount = %d, want 2 unreachable alerts", snap.NeedsYouCount)
	}
	var foundOffline bool
	for _, l := range snap.Lanes {
		if l.Host == "hetzner-down" && l.Offline {
			foundOffline = true
		}
	}
	if !foundOffline {
		t.Fatalf("expected hetzner-down lane with Offline=true, got %+v", snap.Lanes)
	}
}

func TestBuildFactorySnapshotAttachesHostSpend(t *testing.T) {
	snap := BuildFactorySnapshot(FactoryInput{
		Tasks: TaskSnapshot{
			Issues: []TaskIssue{
				{ID: "ab-1", Title: "Run", Status: "in_progress", Workspace: "nucbox"},
			},
		},
		HostSpend: map[string]string{
			"nucbox": "$12.50 · 150.0K",
		},
	})
	if len(snap.Lanes) != 1 || snap.Lanes[0].SpendSummary != "$12.50 · 150.0K" {
		t.Fatalf("expected SpendSummary on nucbox lane, got %+v", snap.Lanes)
	}
}
