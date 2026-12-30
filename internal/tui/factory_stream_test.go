package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestNormalizeFactoryStage(t *testing.T) {
	cases := []struct {
		raw      string
		want     FactoryStreamStage
		label    string
		pipeline int
		needsYou bool
	}{
		{"Backlog", StageBacklog, "Backlog", 0, false},
		{"queued", StageBacklog, "Backlog", 0, false},
		{"pending", StageBacklog, "Backlog", 0, false},
		{"In progress", StageInProgress, "In progress", 1, false},
		{"in_progress", StageInProgress, "In progress", 1, false},
		{"running", StageInProgress, "In progress", 1, false},
		{"PR", StagePR, "PR", 2, false},
		{"pr-review", StagePR, "PR", 2, false},
		{"in review", StagePR, "PR", 2, false},
		{"Merged/Done", StageMergedDone, "Merged/Done", 3, false},
		{"completed", StageMergedDone, "Merged/Done", 3, false},
		{"closed", StageMergedDone, "Merged/Done", 3, false},
		{"Needs input", StageNeedsInput, "Needs input", -1, true},
		{"needs-you", StageNeedsInput, "Needs input", -1, true},
		{"waiting", StageNeedsInput, "Needs input", -1, true},
		{"Blocked", StageBlocked, "Blocked", -1, true},
		{"deferred", StageBlocked, "Blocked", -1, true},
		{"Stalled", StageStalled, "Stalled", -1, true},
		{"Failed", StageFailed, "Failed", -1, true},
		{"error", StageFailed, "Failed", -1, true},
		{"Canceled", StageCanceled, "Canceled", -1, false},
		{"cancelled", StageCanceled, "Canceled", -1, false},
		{"  custom-phase\x1b[31m  ", StageUnknown, "Unknown", -1, false},
	}

	for _, tc := range cases {
		got := NormalizeFactoryStage(tc.raw)
		if got != tc.want {
			t.Errorf("NormalizeFactoryStage(%q) = %q, want %q", tc.raw, got, tc.want)
		}
		if got.Label() != tc.label {
			t.Errorf("stage %q label = %q, want %q", got, got.Label(), tc.label)
		}
		if got.PipelineIndex() != tc.pipeline {
			t.Errorf("stage %q pipelineIndex = %d, want %d", got, got.PipelineIndex(), tc.pipeline)
		}
		if got.IsPipeline() != (tc.pipeline >= 0) {
			t.Errorf("stage %q IsPipeline mismatch", got)
		}
		if got.IsNeedsYou() != tc.needsYou {
			t.Errorf("stage %q IsNeedsYou = %v, want %v", got, got.IsNeedsYou(), tc.needsYou)
		}
	}
}

func TestFormatRelativeTimestampAndCompactAge(t *testing.T) {
	now := time.Date(2026, 12, 28, 23, 0, 0, 0, time.UTC)

	cases := []struct {
		raw       string
		wantText  string
		wantAge   int64
		wantValid bool
	}{
		{"", "", 0, false},
		{"2026-12-28T22:59:55Z", "just now", 5, true},
		{"2026-12-28T22:59:30Z", "30s ago", 30, true},
		{"2026-12-28T22:50:00Z", "10m ago", 600, true},
		{"2026-12-28T22:49:55.250Z", "10m ago", 604, true},
		{"2026-12-28T21:00:00Z", "2h ago", 7200, true},
		{"2026-12-28T21:48:00Z", "1h 12m ago", 4320, true},
		{"2026-12-25T23:00:00Z", "3d ago", 259200, true},
		{"2026-12-28T23:05:00Z", "in 5m", -300, true},
		{"4m", "4m ago", 240, true},
		{"18m ago", "18m ago", 1080, true},
		{"1h 12m", "1h 12m ago", 4320, true},
		{"1h12m", "1h 12m ago", 4320, true},
		{"2d", "2d ago", 172800, true},
		{"0s", "just now", 0, true},
		{"just now", "just now", 0, true},
		{"yesterday\x07\u202e", "yesterday", 0, false},
		{"yesterday\x1b[31m", "yesterday[31m", 0, false},
	}

	for _, tc := range cases {
		got, age, ok := FormatRelativeTimestamp(tc.raw, now)
		if got != tc.wantText || ok != tc.wantValid {
			t.Errorf("FormatRelativeTimestamp(%q) = (%q, %d, %v), want (%q, %d, %v)",
				tc.raw, got, age, ok, tc.wantText, tc.wantAge, tc.wantValid)
		}
		if ok && age != tc.wantAge {
			t.Errorf("FormatRelativeTimestamp(%q) age = %d, want %d", tc.raw, age, tc.wantAge)
		}
	}
}

func TestFactoryEventStreamNeedsYouPinningAndAttentionLinking(t *testing.T) {
	now := time.Date(2026, 12, 28, 23, 0, 0, 0, time.UTC)
	snap := core.FactorySnapshot{
		Attention: []core.FactoryAttentionItem{
			{
				Kind:   "needs-input",
				ID:     "ac-20",
				Host:   "macmini",
				Reason: "approval required",
				Since:  "2026-12-28T22:45:00Z",
				Tone:   core.ToneFail,
			},
		},
		Lanes: []core.FactoryHostLane{
			{Host: "nucbox"},
			{Host: "macmini"},
			{Host: "local"},
		},
		Events: []core.FactoryEvent{
			{ID: "ac-10", Title: "Shipped PR", FromStage: "PR", ToStage: "Merged/Done", Host: "nucbox", At: "2026-12-28T22:55:00Z", Tone: core.ToneOK},
			{ID: "ac-30", Title: "Queued worker", FromStage: "Backlog", ToStage: "Blocked", Host: "nucbox", At: "20m", Tone: core.ToneWarn},
			{ID: "ac-12", Title: "Review PR", FromStage: "In progress", ToStage: "PR", Host: "nucbox", At: "4m", Tone: core.ToneInfo},
			{ID: "ac-19", Title: "Stalled build", FromStage: "In progress", ToStage: "Stalled", Host: "macmini", At: "18m", Tone: core.ToneFail},
			{ID: "ac-20", Title: "Deploy release", FromStage: "In progress", ToStage: "Needs input", At: "", Tone: core.ToneFail},
		},
	}

	stream := NewFactoryEventStream(snap, now)
	entries := stream.Entries()
	if len(entries) != 5 {
		t.Fatalf("len(entries) = %d, want 5", len(entries))
	}

	// Expected order with Needs You pinning:
	// 0: ac-20 (Needs input, urgency 0) — inherits host "macmini" and Since "15m ago" from Attention
	// 1: ac-19 (Stalled, urgency 1)
	// 2: ac-30 (Blocked, urgency 3)
	// 3: ac-12 (PR, routine, 4m ago) — more recent than 5m ago
	// 4: ac-10 (Merged/Done, routine, 5m ago)
	wantOrder := []string{"ac-20", "ac-19", "ac-30", "ac-12", "ac-10"}
	for i, wantID := range wantOrder {
		if entries[i].ID != wantID {
			t.Errorf("entry[%d].ID = %q, want %q (full order: %v)", i, entries[i].ID, wantID, entryIDs(entries))
		}
	}

	if entries[0].Host != "macmini" {
		t.Errorf("linked attention host = %q, want macmini", entries[0].Host)
	}
	if entries[0].AttentionReason != "approval required" {
		t.Errorf("linked attention reason = %q, want 'approval required'", entries[0].AttentionReason)
	}
	if entries[0].RelativeTime != "15m ago" {
		t.Errorf("linked attention relative time = %q, want '15m ago'", entries[0].RelativeTime)
	}

	counts := stream.Counts()
	if counts.Total != 5 || counts.Filtered != 5 || counts.NeedsYou != 3 {
		t.Errorf("unexpected counts: %+v", counts)
	}
	if counts.PR != 1 || counts.MergedDone != 1 || counts.OffTrack != 3 {
		t.Errorf("unexpected stage counts: %+v", counts)
	}

	// Disable Needs You pinning -> pure recency sort across all entries (4m, 5m, 15m, 18m, 20m).
	stream.SetFilter(FactoryStreamFilter{DisablePinNeedsYou: true})
	unpinned := entryIDs(stream.Entries())
	wantUnpinned := []string{"ac-12", "ac-10", "ac-20", "ac-19", "ac-30"}
	for i, wantID := range wantUnpinned {
		if unpinned[i] != wantID {
			t.Errorf("unpinned[%d] = %q, want %q (got %v)", i, unpinned[i], wantID, unpinned)
		}
	}
}

func TestFactoryEventStreamFiltersAndCycling(t *testing.T) {
	now := time.Date(2026, 12, 28, 23, 0, 0, 0, time.UTC)
	snap := sampleFactorySnapshot()
	stream := NewFactoryEventStream(snap, now)

	hosts := stream.Hosts()
	if len(hosts) < 2 {
		t.Fatalf("expected at least 2 hosts, got %v", hosts)
	}

	// Filter by host (case-insensitive).
	stream.SetHost("NUCBOX")
	for _, e := range stream.Entries() {
		if !strings.EqualFold(e.Host, "nucbox") {
			t.Errorf("expected only nucbox entries, got host %q (%s)", e.Host, e.ID)
		}
	}
	if stream.Counts().Filtered == 0 {
		t.Fatal("expected at least one nucbox transition")
	}

	// Filter by stage + reset.
	stream.ResetFilters()
	stream.SetStage(StageMergedDone)
	if len(stream.Entries()) != 1 || stream.Entries()[0].ID != "ac-10" {
		t.Errorf("expected only merged ac-10, got %v", entryIDs(stream.Entries()))
	}

	// NeedsYouOnly toggle.
	stream.ResetFilters()
	if !stream.ToggleNeedsYouOnly() {
		t.Fatal("ToggleNeedsYouOnly should return true")
	}
	if len(stream.Entries()) == 0 {
		t.Fatal("expected Needs You entries in sampleFactorySnapshot")
	}
	for _, e := range stream.Entries() {
		if !e.NeedsYou {
			t.Errorf("non-NeedsYou entry %q leaked through NeedsYouOnly filter", e.ID)
		}
	}

	// Query matching across detail / title / host.
	stream.ResetFilters()
	stream.SetQuery("probe schemas")
	if len(stream.Entries()) != 1 || stream.Entries()[0].ID != "ac-10" {
		t.Errorf("query 'probe schemas' matched %v, want [ac-10]", entryIDs(stream.Entries()))
	}

	// Host cycle returns through every host and wraps to "".
	stream.ResetFilters()
	seen := 0
	for {
		h := stream.CycleHost()
		if h == "" {
			break
		}
		seen++
		if seen > len(hosts)+1 {
			t.Fatal("CycleHost did not wrap back to empty")
		}
	}
	if seen != len(hosts) {
		t.Errorf("CycleHost visited %d hosts, want %d", seen, len(hosts))
	}

	// Stage cycle wraps back to empty.
	visitedStages := 0
	for {
		st := stream.CycleStage()
		if st == "" {
			break
		}
		visitedStages++
		if visitedStages > 10 {
			t.Fatal("CycleStage did not wrap")
		}
	}
	if visitedStages != 5 {
		t.Errorf("CycleStage visited %d stages, want 5", visitedStages)
	}
}

func TestFactoryEventStreamNavigationAndRendering(t *testing.T) {
	now := time.Date(2026, 12, 28, 23, 0, 0, 0, time.UTC)
	snap := core.FactorySnapshot{
		Lanes: []core.FactoryHostLane{{Host: "nucbox"}, {Host: "macmini"}},
		Events: []core.FactoryEvent{
			{ID: "ac-1", Title: "Backlog item", FromStage: "Backlog", ToStage: "Queued", Host: "nucbox", Tone: core.ToneInfo},
			{ID: "ac-2", Title: "Build step", FromStage: "Backlog", ToStage: "In progress", Host: "nucbox", At: "2m", Tone: core.ToneOK},
			{ID: "ac-3", Title: "Open PR", FromStage: "In progress", ToStage: "PR", Host: "macmini", At: "6m", Tone: core.ToneInfo},
			{ID: "ac-4", Title: "Landed", FromStage: "PR", ToStage: "Merged/Done", Host: "macmini", At: "2026-12-28T22:40:00Z", Tone: core.ToneOK},
			{ID: "ac-5", Title: "Approve deploy\x1b[31m", FromStage: "In progress", ToStage: "Needs input", Host: "macmini", Detail: "signoff", At: "1m", Tone: core.ToneFail},
		},
	}

	stream := NewFactoryEventStream(snap, now)
	th := asciiTheme().WithASCII(true)

	// Navigation + JumpNextNeedsYou.
	stream.MoveDown()
	if stream.Cursor() != 1 {
		t.Fatalf("cursor after MoveDown = %d, want 1", stream.Cursor())
	}
	if !stream.JumpNextNeedsYou() {
		t.Fatal("JumpNextNeedsYou should find pinned ac-5 at index 0")
	}
	sel, ok := stream.Selected()
	if !ok || sel.ID != "ac-5" {
		t.Fatalf("selected after JumpNextNeedsYou = %+v (ok=%v), want ac-5", sel, ok)
	}
	stream.MoveUp() // clamped at 0
	if stream.Cursor() != 0 {
		t.Fatalf("cursor after MoveUp at 0 = %d", stream.Cursor())
	}

	// RenderPipelineStrip contains all 4 canonical stages and Needs You count.
	strip := stream.RenderPipelineStrip(th, 120)
	for _, want := range []string{"Backlog 1", "In progress 1", "PR 1", "Merged/Done 1", "needs you 1"} {
		if !strings.Contains(strip, want) {
			t.Errorf("pipeline strip missing %q:\n%s", want, strip)
		}
	}

	// RenderPanel includes Needs You highlight, transitions, hosts, relative times, and no raw ANSI escape.
	panelLines := stream.RenderPanel(th, 110, 14, true)
	out := strings.Join(panelLines, "\n")
	for _, want := range []string{
		"Moving Cards 5",
		"1 needs you",
		"Needs You",
		"ac-5",
		"In progress > Needs input",
		"@macmini",
		"1m ago",
		"20m ago",
		"Timeline",
		"ac-4",
		"PR > Merged/Done",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered panel missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b[") {
		t.Errorf("rendered ASCII panel leaked ANSI escape sequence:\n%q", out)
	}

	// Height clipping shows more marker instead of overflowing.
	tight := stream.RenderLines(th, 80, 4)
	if len(tight) != 4 {
		t.Errorf("tight RenderLines len = %d, want 4", len(tight))
	}
	if len(tight) > 0 && !strings.Contains(tight[len(tight)-1], "more") {
		t.Errorf("expected more marker on last clipped line, got %q", tight[len(tight)-1])
	}

	// Empty filtered state produces clear message.
	stream.SetQuery("does-not-exist-anywhere")
	emptyLines := strings.Join(stream.RenderLines(th, 80, 10), "\n")
	if !strings.Contains(emptyLines, "no transitions matching active filters") {
		t.Errorf("expected filtered empty state, got:\n%s", emptyLines)
	}

	// Empty snapshot produces idle message.
	idle := NewFactoryEventStream(core.FactorySnapshot{}, now)
	if _, ok := idle.Selected(); ok {
		t.Error("expected no selected entry on empty stream")
	}
	idleOut := strings.Join(idle.RenderLines(th, 80, 10), "\n")
	if !strings.Contains(idleOut, "no recent card transitions") {
		t.Errorf("expected idle empty state, got:\n%s", idleOut)
	}
}

func entryIDs(entries []FactoryStreamEntry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.ID
	}
	return out
}
