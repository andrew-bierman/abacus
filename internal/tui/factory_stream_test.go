package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestNormalizeFactoryStageCanonicalAndOffTrack(t *testing.T) {
	cases := []struct {
		raw      string
		want     FactoryCardStage
		offTrack bool
		needsYou bool
	}{
		// Canonical lifecycle: Backlog -> In progress -> PR -> Merged/Done.
		{"", StageBacklog, false, false},
		{"Backlog", StageBacklog, false, false},
		{"Queued", StageBacklog, false, false},
		{"ready", StageBacklog, false, false},
		{"pending", StageBacklog, false, false},
		{"to-do", StageBacklog, false, false},
		{"unknown-custom", StageBacklog, false, false},

		{"In progress", StageInProgress, false, false},
		{"in_progress", StageInProgress, false, false},
		{"running", StageInProgress, false, false},
		{"implementing", StageInProgress, false, false},
		{"building", StageInProgress, false, false},

		{"PR", StagePR, false, false},
		{"PR/Review", StagePR, false, false},
		{"pr-review", StagePR, false, false},
		{"Pull Request", StagePR, false, false},
		{"in review", StagePR, false, false},
		{"gating", StagePR, false, false},

		{"Merged/Done", StageMergedDone, false, false},
		{"Done", StageMergedDone, false, false},
		{"merged", StageMergedDone, false, false},
		{"completed", StageMergedDone, false, false},
		{"closed", StageMergedDone, false, false},
		{"PR merged", StageMergedDone, false, false},

		// Off-track stages.
		{"Needs input", StageNeedsInput, true, true},
		{"needs-input", StageNeedsInput, true, true},
		{"needs_human", StageNeedsInput, true, true},
		{"Waiting for input", StageNeedsInput, true, true},
		{"approval required", StageNeedsInput, true, true},

		{"Blocked", StageBlocked, true, true},
		{"deferred", StageBlocked, true, true},
		{"on-hold", StageBlocked, true, true},
		{"PR blocked", StageBlocked, true, true},

		{"Stalled", StageStalled, true, true},
		{"timed out", StageStalled, true, true},
		{"stuck", StageStalled, true, true},

		{"Failed", StageFailed, true, true},
		{"gate_failed", StageFailed, true, true},
		{"error", StageFailed, true, true},
		{"PR failed", StageFailed, true, true},

		{"Canceled", StageCanceled, true, false},
		{"cancelled", StageCanceled, true, false},
		{"aborted", StageCanceled, true, false},
		{"interrupted", StageCanceled, true, false},

		// Hostile control & bidi chars stripped before classification.
		{"In\u202E progress\x1b", StageInProgress, false, false},
		{"Needs\x00 input\u200B", StageNeedsInput, true, true},
	}

	for _, tc := range cases {
		got := NormalizeFactoryStage(tc.raw)
		if got != tc.want {
			t.Errorf("NormalizeFactoryStage(%q) = %q, want %q", tc.raw, got, tc.want)
		}
		if got.IsOffTrack() != tc.offTrack {
			t.Errorf("stage %q IsOffTrack() = %v, want %v", got, got.IsOffTrack(), tc.offTrack)
		}
		if got.NeedsYou() != tc.needsYou {
			t.Errorf("stage %q NeedsYou() = %v, want %v", got, got.NeedsYou(), tc.needsYou)
		}
	}

	// Verify canonical index ordering: Backlog(0) < In progress(1) < PR(2) < Merged/Done(3).
	for i, st := range CanonicalFactoryStages {
		if got := st.CanonicalIndex(); got != i {
			t.Errorf("CanonicalFactoryStages[%d] (%q).CanonicalIndex() = %d, want %d", i, st, got, i)
		}
	}
	for _, st := range OffTrackFactoryStages {
		if got := st.CanonicalIndex(); got != -1 {
			t.Errorf("OffTrackFactoryStages (%q).CanonicalIndex() = %d, want -1", st, got)
		}
	}
}

func TestFormatFactoryRelativeTime(t *testing.T) {
	now := time.Date(2026, 12, 28, 23, 0, 0, 0, time.UTC)
	cases := []struct {
		raw  string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"2026-12-28T23:00:00Z", "just now"},
		{"2026-12-28T22:59:51Z", "just now"},
		{"2026-12-28T23:00:03Z", "just now"},
		{"2026-12-28T22:59:50Z", "10s ago"},
		{"2026-12-28T22:55:00Z", "5m ago"},
		{"2026-12-28T22:54:59.750Z", "5m ago"},
		{"2026-12-28T21:48:00Z", "1h 12m ago"},
		{"2026-12-28T21:00:00Z", "2h ago"},
		{"2026-12-26T23:00:00Z", "2d ago"},
		{"2026-12-28T23:05:00Z", "in 5m"},
		{"2026-12-29T00:55:00+02:00", "5m ago"},
		// Non-dates pass through sanitized.
		{"4m", "4m"},
		{"yesterday", "yesterday"},
		{"  5m\x00 ago\u202E\n", "5m ago"},
	}

	for _, tc := range cases {
		got := FormatFactoryRelativeTime(tc.raw, now)
		if got != tc.want {
			t.Errorf("FormatFactoryRelativeTime(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	// Zero now passes ISO timestamp through sanitized without panicking.
	if got := FormatFactoryRelativeTime("2026-12-28T22:55:00Z", time.Time{}); got != "2026-12-28T22:55:00Z" {
		t.Errorf("zero now = %q, want sanitized ISO passthrough", got)
	}
}

func TestBuildFactoryEventStreamNeedsYouOrderingAndTonePromotion(t *testing.T) {
	now := time.Date(2026, 12, 28, 23, 0, 0, 0, time.UTC)
	snap := core.FactorySnapshot{
		Lanes: []core.FactoryHostLane{
			{Host: "nucbox"},
			{Host: "macmini"},
		},
		Events: []core.FactoryEvent{
			{ID: "card-done-old", FromStage: "PR", ToStage: "Merged/Done", Host: "nucbox", At: "2026-12-28T22:30:00Z", Tone: core.ToneOK},
			{ID: "card-canceled", FromStage: "In progress", ToStage: "Cancelled", Host: "nucbox", At: "2026-12-28T22:59:00Z", Tone: core.ToneMuted},
			{ID: "card-blocked", FromStage: "Backlog", ToStage: "Blocked", Host: "macmini", At: "2026-12-28T22:40:00Z", Tone: core.ToneInfo},
			{ID: "card-failed", FromStage: "In progress", ToStage: "Failed", Host: "nucbox", At: "2026-12-28T22:50:00Z", Tone: core.ToneOK},
			{ID: "card-stalled-old", FromStage: "In progress", ToStage: "Stalled", Host: "macmini", At: "2026-12-28T22:20:00Z", Tone: core.ToneFail},
			{ID: "card-stalled-new", FromStage: "In progress", ToStage: "Stalled", Host: "macmini", At: "2026-12-28T22:55:00Z", Tone: core.ToneFail},
			{ID: "card-needs-input", FromStage: "PR", ToStage: "Needs input", Host: "nucbox", At: "2026-12-28T22:45:00Z"},
			{ID: "card-pr-new", FromStage: "In progress", ToStage: "PR/Review", Host: "nucbox", At: "2026-12-28T22:58:00Z", Tone: core.ToneInfo},
			{ID: "card-queued", FromStage: "Backlog", ToStage: "Queued", Host: "macmini", Tone: core.ToneInfo},
		},
	}

	stream := BuildFactoryEventStream(snap, FactoryStreamFilter{}, now)
	if stream.TotalCount != 9 || stream.NeedsYouCount != 5 || stream.TotalNeedsYouCount != 5 {
		t.Fatalf("counts = total:%d needsYou:%d totalNeedsYou:%d, want 9/5/5",
			stream.TotalCount, stream.NeedsYouCount, stream.TotalNeedsYouCount)
	}

	wantOrder := []string{
		"card-needs-input", // Needs input (prio 0)
		"card-stalled-new", // Stalled (prio 1, newer 22:55)
		"card-stalled-old", // Stalled (prio 1, older 22:20)
		"card-failed",      // Failed (prio 2)
		"card-blocked",     // Blocked (prio 3)
		"card-canceled",    // Non-Needs-You, newest ISO (22:59)
		"card-pr-new",      // Non-Needs-You, ISO (22:58)
		"card-done-old",    // Non-Needs-You, ISO (22:30)
		"card-queued",      // Non-Needs-You, untimestamped
	}
	gotOrder := make([]string, len(stream.Items))
	for i, it := range stream.Items {
		gotOrder[i] = it.ID
	}
	if strings.Join(gotOrder, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("order = %v, want %v", gotOrder, wantOrder)
	}

	// Needs You tone promotion: needs-input/failed get ToneFail, blocked gets ToneWarn.
	if stream.Items[0].Tone != core.ToneFail {
		t.Errorf("card-needs-input tone = %q, want fail", stream.Items[0].Tone)
	}
	if stream.Items[3].Tone != core.ToneFail {
		t.Errorf("card-failed tone = %q, want fail", stream.Items[3].Tone)
	}
	if stream.Items[4].Tone != core.ToneWarn {
		t.Errorf("card-blocked tone = %q, want warn", stream.Items[4].Tone)
	}
	// Canceled is off-track, NOT Needs You.
	if !stream.Items[5].OffTrack || stream.Items[5].NeedsYou {
		t.Errorf("card-canceled offTrack=%v needsYou=%v, want true/false", stream.Items[5].OffTrack, stream.Items[5].NeedsYou)
	}
	// TransitionLabel collapses same-stage Backlog->Queued into "Backlog".
	if got := stream.Items[8].TransitionLabel("→"); got != "Backlog" {
		t.Errorf("card-queued TransitionLabel = %q, want Backlog", got)
	}
	if got := stream.Items[6].TransitionLabel("→"); got != "In progress → PR" {
		t.Errorf("card-pr-new TransitionLabel = %q, want In progress → PR", got)
	}
}

func TestBuildFactoryEventStreamHostTextAndNeedsOnlyFilters(t *testing.T) {
	now := time.Date(2026, 12, 28, 23, 0, 0, 0, time.UTC)
	snap := core.FactorySnapshot{
		Lanes: []core.FactoryHostLane{
			{Host: "nucbox"},
			{Host: "hetzner-5"},
		},
		Events: []core.FactoryEvent{
			{ID: "ac-1", Title: "Fix parser", FromStage: "In progress", ToStage: "Needs input", Host: "nucbox", Detail: "approval", At: "2026-12-28T22:55:00Z", Tone: core.ToneFail},
			{ID: "ac-2", Title: "Ship PR", FromStage: "In progress", ToStage: "PR/Review", Host: "nucbox", Detail: "ci green", At: "2026-12-28T22:50:00Z", Tone: core.ToneOK},
			{ID: "ac-3", Title: "Deploy box", FromStage: "Backlog", ToStage: "Blocked", Host: "macmini", Detail: "missing secret", Tone: core.ToneWarn},
			{ID: "ac-4", Title: "Unassigned queue item", FromStage: "Backlog", ToStage: "Queued", Tone: core.ToneInfo},
		},
	}

	// Available hosts include both lane hosts and event hosts, sorted case-insensitively.
	all := BuildFactoryEventStream(snap, FactoryStreamFilter{}, now)
	if got := strings.Join(all.Hosts, ","); got != "hetzner-5,macmini,nucbox" {
		t.Fatalf("Hosts = %q, want hetzner-5,macmini,nucbox", got)
	}

	// Host filter (case-insensitive, trimmed).
	byHost := BuildFactoryEventStream(snap, FactoryStreamFilter{Host: "  NUCBOX "}, now)
	if len(byHost.Items) != 2 || byHost.NeedsYouCount != 1 || byHost.TotalNeedsYouCount != 2 {
		t.Fatalf("byHost = len:%d needs:%d totalNeeds:%d, want 2/1/2", len(byHost.Items), byHost.NeedsYouCount, byHost.TotalNeedsYouCount)
	}
	if byHost.Items[0].ID != "ac-1" || byHost.Items[1].ID != "ac-2" {
		t.Fatalf("byHost IDs = %q, %q", byHost.Items[0].ID, byHost.Items[1].ID)
	}

	// Host with lane but 0 events returns empty filtered list while preserving TotalCount and Hosts.
	emptyHost := BuildFactoryEventStream(snap, FactoryStreamFilter{Host: "hetzner-5"}, now)
	if len(emptyHost.Items) != 0 || emptyHost.TotalCount != 4 || len(emptyHost.Hosts) != 3 {
		t.Fatalf("emptyHost unexpected: %+v", emptyHost)
	}

	// Free-text filter matches multi-word AND queries across fields, normalized stages, relative times, and "needs you".
	byQuery := BuildFactoryEventStream(snap, FactoryStreamFilter{Query: "nucbox 5m ago"}, now)
	if len(byQuery.Items) != 1 || byQuery.Items[0].ID != "ac-1" {
		t.Fatalf("byQuery(nucbox 5m ago) = %+v, want [ac-1]", byQuery.Items)
	}

	byNeedsPhrase := BuildFactoryEventStream(snap, FactoryStreamFilter{Query: "needs you macmini"}, now)
	if len(byNeedsPhrase.Items) != 1 || byNeedsPhrase.Items[0].ID != "ac-3" {
		t.Fatalf("byNeedsPhrase = %+v, want [ac-3]", byNeedsPhrase.Items)
	}

	// Raw stage name ("queued") still matches after normalization to Backlog.
	byRawStage := BuildFactoryEventStream(snap, FactoryStreamFilter{Query: "queued"}, now)
	if len(byRawStage.Items) != 1 || byRawStage.Items[0].ID != "ac-4" {
		t.Fatalf("byRawStage(queued) = %+v, want [ac-4]", byRawStage.Items)
	}

	// NeedsOnly combined with host filter.
	needsOnNucbox := BuildFactoryEventStream(snap, FactoryStreamFilter{Host: "nucbox", NeedsOnly: true}, now)
	if len(needsOnNucbox.Items) != 1 || needsOnNucbox.Items[0].ID != "ac-1" {
		t.Fatalf("needsOnNucbox = %+v, want [ac-1]", needsOnNucbox.Items)
	}
}

// TestFactoryEventStreamGoldenParity verifies identical classification, filtering,
// ordering, stage counts, and relative timestamps on the shared contract golden fixture.
// Matches `FactoryEventStreamTests.goldenSnapshotParity` in `AbacusKitTests`.
func TestFactoryEventStreamGoldenParity(t *testing.T) {
	path := filepath.Join("..", "cli", "testdata", "contract", "factory.golden.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read factory.golden.json: %v", err)
	}
	var snap core.FactorySnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatalf("unmarshal factory.golden.json: %v", err)
	}

	now := time.Date(2026, 11, 19, 12, 5, 0, 0, time.UTC)
	stream := BuildFactoryEventStream(snap, FactoryStreamFilter{}, now)

	if stream.TotalCount != 23 {
		t.Fatalf("TotalCount = %d, want 23", stream.TotalCount)
	}
	if stream.NeedsYouCount != 5 || stream.TotalNeedsYouCount != 5 {
		t.Fatalf("NeedsYouCount = %d/%d, want 5/5", stream.NeedsYouCount, stream.TotalNeedsYouCount)
	}
	if got := strings.Join(stream.Hosts, ","); got != "local,operators-mac" {
		t.Fatalf("Hosts = %q, want local,operators-mac", got)
	}

	wantIDs := []string{
		"T-2", "T-3", "Q-2", "ac-25", "ac-27",
		"H-2", "H-1", "H-3",
		"T-1", "T-2", "Q-1",
		"ac-01", "ac-03", "ac-04", "ac-09", "ac-12", "ac-15", "ac-16",
		"ac-20", "ac-21", "ac-30", "ac-33", "ac-36",
	}
	gotIDs := make([]string, len(stream.Items))
	for i, it := range stream.Items {
		gotIDs[i] = it.ID
	}
	if strings.Join(gotIDs, ",") != strings.Join(wantIDs, ",") {
		t.Fatalf("golden IDs =\n%v\nwant\n%v", gotIDs, wantIDs)
	}

	// Verify stage counts across canonical and off-track stages.
	wantCounts := map[FactoryCardStage]int{
		StageBacklog:    8,
		StageInProgress: 5,
		StagePR:         0,
		StageMergedDone: 5,
		StageNeedsInput: 1,
		StageStalled:    1,
		StageFailed:     0,
		StageBlocked:    3,
		StageCanceled:   0,
	}
	for st, want := range wantCounts {
		if got := stream.CountFor(st); got != want {
			t.Errorf("CountFor(%q) = %d, want %d", st, got, want)
		}
	}

	// Verify relative timestamps on the three history events.
	if stream.Items[5].ID != "H-2" || stream.Items[5].RelativeAt != "5m ago" {
		t.Errorf("H-2 relativeAt = %q, want 5m ago", stream.Items[5].RelativeAt)
	}
	if stream.Items[6].ID != "H-1" || stream.Items[6].RelativeAt != "1h 5m ago" {
		t.Errorf("H-1 relativeAt = %q, want 1h 5m ago", stream.Items[6].RelativeAt)
	}
	if stream.Items[7].ID != "H-3" || stream.Items[7].RelativeAt != "2h 5m ago" {
		t.Errorf("H-3 relativeAt = %q, want 2h 5m ago", stream.Items[7].RelativeAt)
	}

	// Verify host and combined filters on golden snapshot.
	opsMac := BuildFactoryEventStream(snap, FactoryStreamFilter{Host: "operators-mac"}, now)
	if len(opsMac.Items) != 4 || opsMac.NeedsYouCount != 2 {
		t.Fatalf("operators-mac filtered = len:%d needs:%d, want 4/2", len(opsMac.Items), opsMac.NeedsYouCount)
	}
	if opsMac.Items[0].ID != "T-2" || opsMac.Items[0].ToStage != StageNeedsInput ||
		opsMac.Items[1].ID != "T-3" || opsMac.Items[1].ToStage != StageStalled {
		t.Fatalf("operators-mac pinned items unexpected: %+v", opsMac.Items[:2])
	}

	localBlocked := BuildFactoryEventStream(snap, FactoryStreamFilter{Host: "local", Query: "blocked"}, now)
	if len(localBlocked.Items) != 2 || localBlocked.Items[0].ID != "ac-25" || localBlocked.Items[1].ID != "ac-27" {
		t.Fatalf("local+blocked = %+v, want [ac-25, ac-27]", localBlocked.Items)
	}
}

func TestRenderFactoryStreamLayoutSafetyAndEmphasis(t *testing.T) {
	now := time.Date(2026, 12, 28, 23, 0, 0, 0, time.UTC)
	snap := sampleFactorySnapshot()
	filter := FactoryStreamFilter{}
	stream := BuildFactoryEventStream(snap, filter, now)

	// Wide render in ASCII theme shows canonical pipeline, pinned Needs You, and relative timestamps.
	lines := renderFactoryStream(asciiTheme(), stream, filter, 90, 20)
	joined := strings.Join(lines, "\n")
	for _, want := range []string{
		"Backlog",
		"In progress",
		"PR",
		"Merged/Done",
		"Needs You",
		"ac-19",
		"ac-10",
		"10m ago",
		"Timeline",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("renderFactoryStream missing %q:\n%s", want, joined)
		}
	}
	// Needs You item ac-19 must appear before non-Needs-You item ac-10.
	if strings.Index(joined, "ac-19") > strings.Index(joined, "ac-10") {
		t.Errorf("expected Needs You item ac-19 pinned before ac-10:\n%s", joined)
	}

	// Width and height invariants across tight and wide viewports, both Unicode and ASCII themes.
	themes := []Theme{asciiTheme(), DefaultTheme()}
	widths := []int{8, 16, 32, 60, 120}
	heights := []int{1, 2, 4, 8, 24}
	for _, th := range themes {
		for _, w := range widths {
			for _, h := range heights {
				out := renderFactoryStream(th, stream, FactoryStreamFilter{Host: "macmini", Query: "ac"}, w, h)
				if len(out) > h {
					t.Fatalf("w=%d h=%d: rendered %d lines (> %d)", w, h, len(out), h)
				}
				for _, ln := range out {
					if lipgloss.Width(ln) > w {
						t.Fatalf("w=%d h=%d: line width %d > %d: %q", w, h, lipgloss.Width(ln), w, ln)
					}
				}
			}
		}
	}

	// Empty and filtered-empty states render cleanly without panics.
	empty := BuildFactoryEventStream(core.FactorySnapshot{}, FactoryStreamFilter{}, now)
	emptyJoined := strings.Join(renderFactoryStream(asciiTheme(), empty, FactoryStreamFilter{}, 60, 10), "\n")
	if !strings.Contains(emptyJoined, "no recent card transitions") {
		t.Errorf("empty render = %q, want no recent card transitions", emptyJoined)
	}

	noMatch := BuildFactoryEventStream(snap, FactoryStreamFilter{Host: "nonexistent"}, now)
	noMatchJoined := strings.Join(renderFactoryStream(asciiTheme(), noMatch, FactoryStreamFilter{Host: "nonexistent"}, 60, 10), "\n")
	if !strings.Contains(noMatchJoined, "no card transitions match filter") {
		t.Errorf("noMatch render = %q, want no card transitions match filter", noMatchJoined)
	}
}
