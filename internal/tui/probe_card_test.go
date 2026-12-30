package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/probes"
)

func sampleFullCard() *probes.CardPayload {
	prog := 62.5
	maxP := 100.0
	minS := 0.0
	maxS := 100.0
	return &probes.CardPayload{
		Schema:      probes.SchemaCardV1,
		ID:          "docker-fleet",
		Title:       "Docker Fleet",
		Subtitle:    "nucbox container health and utilization",
		Icon:        "shippingbox",
		Tone:        "ok",
		Host:        "nucbox",
		CollectedAt: "2026-12-28T23:55:00Z",
		Blocks: []probes.CardBlock{
			{
				Type:  probes.BlockStat,
				Label: "Running",
				Value: "6",
				Unit:  "containers",
				Delta: "+1",
				Tone:  "ok",
				Hint:  "Up since boot",
			},
			{
				Type:     probes.BlockProgress,
				Label:    "Memory Budget",
				Progress: &prog,
				Max:      &maxP,
				Display:  "5.0/8.0G",
				Tone:     "info",
				Hint:     "Within target",
			},
			{
				Type:  probes.BlockBadge,
				Label: "Healthy",
				Text:  "All 6 containers passing checks",
				Tone:  "ok",
			},
			{
				Type: probes.BlockKVList,
				Items: []probes.KVItem{
					{Key: "Socket", Value: "/var/run/docker.sock", Copyable: true},
					{Key: "Driver", Value: "overlay2", Tone: "neutral"},
				},
			},
			{
				Type: probes.BlockTable,
				Columns: []probes.TableColumn{
					{Key: "name", Label: "Container", Align: probes.AlignLeft},
					{Key: "state", Label: "State", Align: probes.AlignCenter},
					{Key: "mem", Label: "Mem", Align: probes.AlignRight},
				},
				Rows: [][]string{
					{"postgres-primary-instance", "healthy", "412 MiB"},
					{"redis-cache", "healthy", "48 MiB"},
				},
			},
			{
				Type:   probes.BlockSparkline,
				Label:  "CPU 15m",
				Values: []float64{10, 15, 22, 40, 35, 28, 19, 14, 18, 25, 30, 21},
				Min:    &minS,
				Max:    &maxS,
				Unit:   "%",
				Tone:   "info",
			},
			{
				Type:        probes.BlockSection,
				Title:       "Quick Triggers",
				Subtitle:    "Declarative safe actions",
				Collapsible: true,
				Collapsed:   false,
				Blocks: []probes.CardBlock{
					{
						Type: probes.BlockAction,
						Action: &probes.CardAction{
							Kind:   probes.ActionRexFocus,
							Label:  "Open Logs",
							Target: "session:01a28a6e-0001",
						},
					},
					{
						Type: probes.BlockAction,
						Action: &probes.CardAction{
							Kind:    probes.ActionPigeonCall,
							Label:   "Restart Redis",
							Machine: "nucbox",
							Action:  "docker.restart",
							Confirm: true,
							Tone:    "warn",
						},
					},
				},
			},
			{
				Type:        probes.BlockSection,
				Title:       "Collapsed Details",
				Collapsible: true,
				Collapsed:   true,
				Blocks: []probes.CardBlock{
					{Type: probes.BlockBadge, Label: "HiddenBadge", Tone: "neutral"},
				},
			},
		},
		Actions: []probes.CardAction{
			{Kind: probes.ActionRefresh, Label: "Refresh", Target: "docker-ps"},
			{Kind: probes.ActionOpenURL, Label: "Docs", URL: "https://docs.docker.com/"},
			{Kind: probes.ActionCopy, Label: "Copy Host", Value: "nucbox"},
		},
	}
}

func assertNoLineOverflow(t *testing.T, rendered string, width int) {
	t.Helper()
	if rendered == "" {
		t.Fatalf("expected non-empty rendered output for width %d", width)
	}
	for i, line := range strings.Split(rendered, "\n") {
		if w := lipgloss.Width(line); w > width {
			t.Errorf("line %d width %d exceeds max %d: %q", i, w, width, line)
		}
	}
}

func TestRenderProbeCardAll8PrimitivesAndZeroOverflow(t *testing.T) {
	card := sampleFullCard()
	plainTheme := NewTheme(lipgloss.NewRenderer(nil))
	plainTheme.plain = true

	widths := []int{40, 60, 80, 100, 120}
	for _, w := range widths {
		for _, ascii := range []bool{false, true} {
			th := plainTheme.WithASCII(ascii)
			out := RenderProbeCardWithTheme(th, card, w)
			assertNoLineOverflow(t, out, w)

			// Verify all 8 primitives appear cleanly in the rendered output.
			for _, want := range []string{
				"Docker Fleet",     // card header
				"Running",          // stat
				"Memory",           // progress
				"(Healthy)",        // badge (NO_COLOR fallback)
				"Socket",           // kv_list
				"Container",        // table header
				"redis-cache",      // table row
				"CPU 15m",          // sparkline
				"Quick Triggers",   // section
				"Open Logs",        // inline action (rex_focus)
				"Restart Redis",    // inline action (pigeon_call + confirm)
				"Collapsed Detail", // collapsed section
				"(1 hidden)",       // collapsed summary
				"Refresh",          // card footer action
				"Docs",             // card footer action
				"Copy Host",        // card footer action
			} {
				if !strings.Contains(out, want) {
					t.Errorf("width=%d ascii=%v: missing %q in:\n%s", w, ascii, want, out)
				}
			}
			// Collapsed section children must remain hidden.
			if strings.Contains(out, "HiddenBadge") {
				t.Errorf("width=%d ascii=%v: collapsed child leaked into output", w, ascii)
			}
		}
	}

	// Default entrypoint also respects width and returns empty for nil/non-positive width.
	assertNoLineOverflow(t, RenderProbeCard(card, 40), 40)
	assertNoLineOverflow(t, RenderProbeCard(card, 110), 110)
	if got := RenderProbeCard(nil, 80); got != "" {
		t.Errorf("RenderProbeCard(nil) = %q, want empty", got)
	}
	if got := RenderProbeCard(card, 0); got != "" {
		t.Errorf("RenderProbeCard(width=0) = %q, want empty", got)
	}
}

func TestRenderProbeCardSanitizesHostileOutputAndHandlesEdgeCases(t *testing.T) {
	r := lipgloss.NewRenderer(nil)
	r.SetColorProfile(termenv.TrueColor)
	th := NewTheme(r)

	hugeSeries := make([]float64, 256)
	for i := range hugeSeries {
		hugeSeries[i] = float64(i % 17)
	}
	card := &probes.CardPayload{
		Schema:      probes.SchemaCardV1,
		ID:          "hostile",
		Title:       "Bad\x1b[31mTitle\nLine2",
		Subtitle:    "Sub\x07\x1b[2J",
		Stale:       true,
		Error:       "timeout\x1b[31m reaching host",
		CollectedAt: "2026-12-28T23:55:00Z",
		Blocks: []probes.CardBlock{
			{Type: probes.BlockSparkline, Label: "Dense Series", Values: hugeSeries, Unit: "ms"},
			{
				Type: probes.BlockTable,
				Columns: []probes.TableColumn{
					{Label: "Col1"}, {Label: "Col2"}, {Label: "Col3"},
					{Label: "Col4"}, {Label: "Col5"}, {Label: "Col6"},
				},
				Rows: [][]string{
					{"very-long-cell-a", "very-long-cell-b", "very-long-cell-c", "d", "e", "f"},
				},
			},
		},
	}

	for _, w := range []int{20, 40, 100} {
		out := RenderProbeCardWithTheme(th, card, w)
		assertNoLineOverflow(t, out, w)
		if strings.Contains(out, "\x1b[2J") || strings.Contains(out, "\x07") {
			t.Errorf("width=%d: unsanitized control/escape sequence leaked", w)
		}
		if w >= 40 && !strings.Contains(out, "[stale]") {
			t.Errorf("width=%d: expected [stale] marker in:\n%s", w, out)
		}
	}
}

func TestRenderProbeCardsGridAndStackedLayoutZeroOverflow(t *testing.T) {
	th := NewTheme(lipgloss.NewRenderer(nil))
	c1 := sampleFullCard()
	c2 := &probes.CardPayload{
		Schema:      probes.SchemaCardV1,
		ID:          "disk-health",
		Title:       "NVMe Health",
		Host:        "macmini",
		CollectedAt: "2026-12-28T23:55:00Z",
		Blocks: []probes.CardBlock{
			{Type: probes.BlockStat, Label: "Temp", Value: "38", Unit: "C", Tone: "ok"},
			{Type: probes.BlockBadge, Label: "SMART OK", Tone: "ok"},
		},
	}

	// Narrow stacked (40 cols) and wide 2-column grid (100, 120 cols).
	for _, w := range []int{40, 80, 100, 120} {
		out := RenderProbeCards(th, []*probes.CardPayload{c1, c2}, w)
		assertNoLineOverflow(t, out, w)
		if !strings.Contains(out, "Docker Fleet") || !strings.Contains(out, "NVMe Health") {
			t.Errorf("width=%d: missing expected cards in:\n%s", w, out)
		}
		// At 100+ cols, both card titles should appear side-by-side on the first line.
		if w >= 100 {
			firstLine := strings.SplitN(out, "\n", 2)[0]
			if !strings.Contains(firstLine, "Docker Fleet") || !strings.Contains(firstLine, "NVMe Health") {
				t.Errorf("width=%d: expected 2-column grid on first line, got %q", w, firstLine)
			}
		}
	}
}

func TestModelWithProbeCardsAddsCardsTabAndRenders(t *testing.T) {
	card := sampleFullCard()
	m := New([]core.Entry{}, WithTab("cards"), WithProbeCards(func(context.Context) []*probes.CardPayload {
		return []*probes.CardPayload{card}
	}))
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if m.tabs[m.sel].name != "Cards" {
		t.Fatalf("selected tab = %q, want Cards", m.tabs[m.sel].name)
	}
	cmd := m.tabs[m.sel].sec.(activator).activate()
	if cmd == nil {
		t.Fatal("expected activate() to return fetch cmd")
	}
	// Run fetch directly via the section's fetch helper and deliver its message.
	ps := m.tabs[m.sel].sec.(*probeCardsSection)
	msg := ps.fetch()()
	m.Update(msg)
	view := m.View()
	if !strings.Contains(view, "Docker Fleet") {
		t.Errorf("expected Cards tab view to render Docker Fleet card, got:\n%s", view)
	}
	assertNoLineOverflow(t, strings.TrimSuffix(view, "\n"), 100)
}

func TestProbeCardsSectionInteractiveActionsCollapseAndFilter(t *testing.T) {
	c1 := sampleFullCard()
	c2 := &probes.CardPayload{
		Schema:      probes.SchemaCardV1,
		ID:          "disk-health",
		Title:       "NVMe Health",
		Host:        "macmini",
		CollectedAt: "2026-12-28T23:55:00Z",
		Blocks: []probes.CardBlock{
			{Type: probes.BlockStat, Label: "Temp", Value: "38", Unit: "C", Tone: "ok"},
		},
	}

	fetches := 0
	var copied []string
	var opened []string
	var handoffs [][]string

	ps := newProbeCardsSection(func(context.Context) []*probes.CardPayload {
		fetches++
		return []*probes.CardPayload{c1, c2}
	})
	ps.copyFn = func(v string) error {
		copied = append(copied, v)
		return nil
	}
	ps.openURLFn = func(u string) error {
		opened = append(opened, u)
		return nil
	}
	ps.handoff = func(argv []string) tea.Cmd {
		handoffs = append(handoffs, argv)
		return nil
	}

	ps.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	ps.Update(ps.fetch()())
	if fetches != 1 {
		t.Fatalf("initial fetches = %d, want 1", fetches)
	}

	// Initially focused target is the first interactive item: copyable KV item "Socket".
	if got := ps.focusedTarget(); got == nil || got.kind != cardTargetKVItem || got.action == nil || got.action.Label != "Socket" {
		t.Fatalf("initial focused target = %+v, want copyable KV item Socket", got)
	}
	if cmd := func() tea.Cmd { _, c := ps.Update(tea.KeyMsg{Type: tea.KeyEnter}); return c }(); cmd != nil {
		ps.Update(cmd())
	}
	if len(copied) != 1 || copied[0] != "/var/run/docker.sock" {
		t.Fatalf("copied after KV enter = %v, want [/var/run/docker.sock]", copied)
	}

	// Next target is collapsible section ("Quick Triggers"), then "Open Logs" (rex_focus).
	ps.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{']'}})
	if got := ps.focusedTarget(); got == nil || got.kind != cardTargetSection || got.sectionTitle != "Quick Triggers" {
		t.Fatalf("focused target = %+v, want Quick Triggers", got)
	}
	ps.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{']'}})
	if got := ps.focusedTarget(); got == nil || got.action == nil || got.action.Label != "Open Logs" {
		t.Fatalf("focused target = %+v, want Open Logs", got)
	}
	ps.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if len(handoffs) != 1 || strings.Join(handoffs[0], " ") != "rex focus session:01a28a6e-0001" {
		t.Fatalf("rex_focus handoffs = %v, want [rex focus session:01a28a6e-0001]", handoffs)
	}

	// Move to "Restart Redis" (confirm=true): Enter prompts, n cancels, Enter+y confirms.
	ps.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{']'}})
	ps.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if ps.pendingConfirm == nil || ps.pendingConfirm.Label != "Restart Redis" {
		t.Fatalf("expected pendingConfirm for Restart Redis, got %+v", ps.pendingConfirm)
	}
	if !strings.Contains(ps.View(), "Confirm") {
		t.Fatalf("expected confirm prompt in view:\n%s", ps.View())
	}
	ps.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if ps.pendingConfirm != nil || !strings.Contains(ps.View(), "canceled") {
		t.Fatalf("expected cancel notice after n, got confirm=%v view=%s", ps.pendingConfirm, ps.View())
	}
	ps.Update(tea.KeyMsg{Type: tea.KeyEnter})
	ps.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if ps.pendingConfirm != nil || !strings.Contains(ps.View(), "pigeon_call") {
		t.Fatalf("expected pigeon_call notice after y, got:\n%s", ps.View())
	}

	// Move to "Collapsed Details" and press Enter to expand it.
	ps.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{']'}})
	if got := ps.focusedTarget(); got == nil || got.kind != cardTargetSection || got.sectionTitle != "Collapsed Details" {
		t.Fatalf("focused target = %+v, want Collapsed Details section", got)
	}
	if strings.Contains(ps.View(), "HiddenBadge") {
		t.Fatal("HiddenBadge should be hidden before expanding")
	}
	ps.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(ps.View(), "HiddenBadge") {
		t.Fatalf("HiddenBadge should be visible after expanding:\n%s", ps.View())
	}

	// Move to footer Refresh -> Docs (open_url) -> Copy Host (copy).
	ps.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{']'}})
	if cmd := func() tea.Cmd { _, c := ps.Update(tea.KeyMsg{Type: tea.KeyEnter}); return c }(); cmd != nil {
		ps.Update(cmd())
	}
	if fetches != 2 {
		t.Fatalf("Refresh action fetches = %d, want 2", fetches)
	}

	ps.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{']'}})
	if cmd := func() tea.Cmd { _, c := ps.Update(tea.KeyMsg{Type: tea.KeyEnter}); return c }(); cmd != nil {
		ps.Update(cmd())
	}
	if len(opened) != 1 || opened[0] != "https://docs.docker.com/" {
		t.Fatalf("opened URLs = %v, want [https://docs.docker.com/]", opened)
	}

	ps.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{']'}})
	if cmd := func() tea.Cmd { _, c := ps.Update(tea.KeyMsg{Type: tea.KeyEnter}); return c }(); cmd != nil {
		ps.Update(cmd())
	}
	if len(copied) != 2 || copied[1] != "nucbox" {
		t.Fatalf("copied = %v, want [/var/run/docker.sock nucbox]", copied)
	}

	// Filter by "macmini" hides Docker Fleet and shows NVMe Health.
	ps.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	for _, r := range "macmini" {
		ps.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	ps.Update(tea.KeyMsg{Type: tea.KeyEnter})
	filteredView := ps.View()
	if strings.Contains(filteredView, "Docker Fleet") || !strings.Contains(filteredView, "NVMe Health") {
		t.Fatalf("unexpected filtered view:\n%s", filteredView)
	}
	assertNoLineOverflow(t, strings.TrimSuffix(filteredView, "\n"), 100)

	// Esc clears filter.
	ps.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if !strings.Contains(ps.View(), "Docker Fleet") {
		t.Fatalf("expected Esc to clear filter and restore Docker Fleet")
	}
}

func TestProbeCardsSectionBlocksUnsafeActions(t *testing.T) {
	ps := newProbeCardsSection(nil)
	ps.openURLFn = func(u string) error {
		t.Fatalf("unsafe URL must not be opened: %s", u)
		return nil
	}
	ps.dispatchAction(probes.CardAction{Kind: probes.ActionOpenURL, Label: "XSS", URL: "javascript:alert(1)"})
	if !strings.Contains(ps.notice, "blocked unsafe URL") {
		t.Fatalf("notice = %q, want blocked unsafe URL", ps.notice)
	}
	ps.dispatchAction(probes.CardAction{Kind: probes.ActionRexFocus, Label: "Flag", Target: "--exec=sh"})
	if !strings.Contains(ps.notice, "unsafe rex target") {
		t.Fatalf("notice = %q, want unsafe rex target", ps.notice)
	}
}

func TestProbeCardsSectionCachesRenderedLinesOnScroll(t *testing.T) {
	ps := newProbeCardsSection(nil)
	ps.th = asciiTheme()
	ps.resize(tea.WindowSizeMsg{Width: 100, Height: 24})
	ps.Update(probeCardsMsg{
		cards: []*probes.CardPayload{{
			Schema: probes.SchemaCardV1,
			Host:   "nucbox",
			ID:     "cache-card",
			Title:  "Cache Card",
			Blocks: []probes.CardBlock{
				{
					Type:        probes.BlockSection,
					Title:       "Details",
					Collapsible: true,
					Blocks: []probes.CardBlock{
						{Type: probes.BlockStat, Label: "CPU", Value: "12%"},
					},
				},
			},
		}},
	})

	_ = ps.View()
	if ps.deckRenderCt != 1 {
		t.Fatalf("initial render count = %d, want 1", ps.deckRenderCt)
	}

	// Scrolling and repeated View() calls must hit the render cache.
	ps.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	_ = ps.View()
	ps.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	_ = ps.View()
	if ps.deckRenderCt != 1 {
		t.Fatalf("expected cache hit across scroll/View, got render count %d", ps.deckRenderCt)
	}

	// Resizing or collapsing a section must invalidate the cache.
	ps.resize(tea.WindowSizeMsg{Width: 80, Height: 24})
	_ = ps.View()
	if ps.deckRenderCt != 2 {
		t.Fatalf("expected cache invalidation on resize, got render count %d", ps.deckRenderCt)
	}
	ps.Update(tea.KeyMsg{Type: tea.KeyEnter})
	_ = ps.View()
	if ps.deckRenderCt != 3 {
		t.Fatalf("expected cache invalidation on section toggle, got render count %d", ps.deckRenderCt)
	}
}

func TestProbeCardsSectionHostFilterPillsAndAutoReset(t *testing.T) {
	c1 := &probes.CardPayload{
		Schema:      probes.SchemaCardV1,
		ID:          "docker",
		Title:       "Docker Fleet",
		Host:        "nucbox",
		Probe:       "docker-ps",
		Source:      "rex-docker",
		CollectedAt: "2026-12-28T23:55:00Z",
		Blocks:      []probes.CardBlock{{Type: probes.BlockStat, Label: "Running", Value: "6"}},
	}
	c2 := &probes.CardPayload{
		Schema:      probes.SchemaCardV1,
		ID:          "nvme",
		Title:       "NVMe Health",
		Host:        "macmini",
		Probe:       "smartctl",
		CollectedAt: "2026-12-28T23:55:00Z",
		Blocks:      []probes.CardBlock{{Type: probes.BlockStat, Label: "Temp", Value: "38", Unit: "C"}},
	}
	c3 := &probes.CardPayload{
		Schema:      probes.SchemaCardV1,
		ID:          "gpu",
		Title:       "GPU Load",
		Host:        "NucBox", // case-insensitive duplicate of nucbox
		CollectedAt: "2026-12-28T23:55:00Z",
		Blocks:      []probes.CardBlock{{Type: probes.BlockStat, Label: "Util", Value: "44%"}},
	}

	ps := newProbeCardsSection(nil)
	ps.th = asciiTheme()
	ps.resize(tea.WindowSizeMsg{Width: 100, Height: 30})
	ps.Update(probeCardsMsg{cards: []*probes.CardPayload{c1, c2, c3}})

	hosts := ps.hosts()
	if len(hosts) != 2 || hosts[0] != "macmini" || hosts[1] != "nucbox" {
		t.Fatalf("hosts = %v, want [macmini nucbox]", hosts)
	}

	viewAll := ps.View()
	assertNoLineOverflow(t, strings.TrimSuffix(viewAll, "\n"), 100)
	if !strings.Contains(viewAll, "[All]") || !strings.Contains(viewAll, "[macmini]") || !strings.Contains(viewAll, "[nucbox]") {
		t.Fatalf("expected host filter pill strip in view:\n%s", viewAll)
	}
	if !strings.Contains(viewAll, "docker-ps") || !strings.Contains(viewAll, "rex-docker") {
		t.Fatalf("expected probe/source metadata line in view:\n%s", viewAll)
	}

	// Press 'h' -> filters to first sorted host ("macmini").
	ps.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'h'}})
	viewMac := ps.View()
	assertNoLineOverflow(t, strings.TrimSuffix(viewMac, "\n"), 100)
	if !strings.Contains(viewMac, "NVMe Health") || strings.Contains(viewMac, "Docker Fleet") {
		t.Fatalf("expected only macmini cards after 1st h:\n%s", viewMac)
	}

	// Press 'h' again -> filters to "nucbox" (matches both "nucbox" and "NucBox").
	ps.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'h'}})
	viewNuc := ps.View()
	assertNoLineOverflow(t, strings.TrimSuffix(viewNuc, "\n"), 100)
	if !strings.Contains(viewNuc, "Docker Fleet") || !strings.Contains(viewNuc, "GPU Load") || strings.Contains(viewNuc, "NVMe Health") {
		t.Fatalf("expected nucbox cards after 2nd h:\n%s", viewNuc)
	}

	// Refresh dropping "nucbox" auto-resets active host back to All.
	ps.Update(probeCardsMsg{cards: []*probes.CardPayload{c2}})
	if got := ps.activeHostFilter(); got != "" {
		t.Fatalf("activeHostFilter after host vanished = %q, want empty", got)
	}
	if !strings.Contains(ps.View(), "NVMe Health") {
		t.Fatalf("expected NVMe Health after auto-reset:\n%s", ps.View())
	}

	// Restore multi-host, filter to macmini, then Esc clears host filter.
	ps.Update(probeCardsMsg{cards: []*probes.CardPayload{c1, c2}})
	if ps.hostFilter != "" {
		t.Fatalf("hostFilter should stay cleared after host returns, got %q", ps.hostFilter)
	}
	ps.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'h'}})
	if ps.activeHostFilter() != "macmini" {
		t.Fatalf("activeHostFilter = %q, want macmini", ps.activeHostFilter())
	}
	ps.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if ps.activeHostFilter() != "" {
		t.Fatalf("activeHostFilter after Esc = %q, want empty", ps.activeHostFilter())
	}

	// Deep block-content search matches nested KV/table/stat values (SwiftUI parity).
	cDeep := sampleFullCard()
	ps.Update(probeCardsMsg{cards: []*probes.CardPayload{cDeep, c2}})
	ps.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	for _, r := range "postgres-primary" {
		ps.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	ps.Update(tea.KeyMsg{Type: tea.KeyEnter})
	deepView := ps.View()
	if !strings.Contains(deepView, "Docker Fleet") || strings.Contains(deepView, "NVMe Health") {
		t.Fatalf("expected deep block search for table cell to match only Docker Fleet:\n%s", deepView)
	}
}

func TestRenderProbeCardStatGridParityAndZeroOverflow(t *testing.T) {
	th := asciiTheme()
	card := &probes.CardPayload{
		Schema:      probes.SchemaCardV1,
		ID:          "metrics",
		Title:       "Cluster KPIs",
		Host:        "nucbox",
		Probe:       "prom-summary",
		Source:      "prometheus",
		CollectedAt: "2026-12-28T23:55:00Z",
		Blocks: []probes.CardBlock{
			{Type: probes.BlockStat, Label: "CPU", Value: "42", Unit: "%", Delta: "+3%", Tone: "ok", Hint: "12 cores"},
			{Type: probes.BlockStat, Label: "Memory", Value: "18.4", Unit: "GiB", Delta: "-0.5", Tone: "info", Hint: "of 32 GiB"},
			{Type: probes.BlockStat, Label: "Queue", Value: "7", Unit: "jobs", Tone: "warn"},
		},
	}

	for _, w := range []int{36, 60, 100, 120} {
		out := RenderProbeCardWithTheme(th, card, w)
		assertNoLineOverflow(t, out, w)
		for _, want := range []string{"Cluster KPIs", "CPU", "42 %", "Memory", "18.4 GiB", "Queue", "7 jobs", "prom-summary"} {
			if !strings.Contains(out, want) {
				t.Errorf("width=%d: missing %q in:\n%s", w, want, out)
			}
		}
		if w >= 100 {
			// On wide terminals (>= 84 inner), all 3 consecutive stats sit side-by-side on one row.
			foundRow := false
			for _, ln := range strings.Split(out, "\n") {
				if strings.Contains(ln, "CPU") && strings.Contains(ln, "Memory") && strings.Contains(ln, "Queue") {
					foundRow = true
					break
				}
			}
			if !foundRow {
				t.Errorf("width=%d: expected 3-column stat grid row containing CPU, Memory, Queue:\n%s", w, out)
			}
		}
	}
}

func TestRenderProbeCardSparklineHintAndActiveToneParity(t *testing.T) {
	if got := cardToneKind("active"); got != KindAccent {
		t.Fatalf("cardToneKind(\"active\") = %v, want KindAccent", got)
	}
	th := asciiTheme()
	card := &probes.CardPayload{
		Schema: probes.SchemaCardV1,
		ID:     "latency",
		Title:  "API Latency",
		Blocks: []probes.CardBlock{
			{
				Type:   probes.BlockSparkline,
				Label:  "p95",
				Values: []float64{12, 18, 22, 19, 15},
				Unit:   "ms",
				Tone:   "active",
				Hint:   "last 15 minutes",
			},
		},
	}
	for _, w := range []int{34, 70, 100} {
		out := RenderProbeCardWithTheme(th, card, w)
		assertNoLineOverflow(t, out, w)
		if !strings.Contains(out, "last 15 minutes") {
			t.Errorf("width=%d: missing sparkline hint in:\n%s", w, out)
		}
	}
}

func TestProbeCardsSectionAutoScrollsFocusedTargetAndSupportsPagingAndFilterEditing(t *testing.T) {
	var cards []*probes.CardPayload
	for i := 0; i < 6; i++ {
		cards = append(cards, &probes.CardPayload{
			Schema: probes.SchemaCardV1,
			ID:     fmt.Sprintf("card-%d", i),
			Title:  fmt.Sprintf("Service Card %d", i),
			Host:   "nucbox",
			Blocks: []probes.CardBlock{
				{Type: probes.BlockStat, Label: "Uptime", Value: "99.9", Unit: "%", Hint: "steady"},
				{Type: probes.BlockKVList, Items: []probes.KVItem{
					{Key: "Endpoint", Value: fmt.Sprintf("https://svc-%d.internal", i), Copyable: true},
				}},
			},
			Actions: []probes.CardAction{
				{Kind: probes.ActionRefresh, Label: fmt.Sprintf("Reload-%d", i)},
			},
		})
	}

	ps := newProbeCardsSection(nil)
	ps.SetTheme(asciiTheme())
	ps.Update(tea.WindowSizeMsg{Width: 72, Height: 10})
	ps.Update(probeCardsMsg{cards: cards})

	// Initial viewport sits at top (scroll.off == 0).
	_ = ps.View()
	if ps.scroll.off != 0 {
		t.Fatalf("initial scroll.off = %d, want 0", ps.scroll.off)
	}

	// Stepping focus forward through later cards scrolls the viewport automatically.
	for i := 0; i < 8; i++ {
		ps.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("]")})
	}
	if ps.scroll.off == 0 {
		t.Fatalf("expected moveFocus to scroll viewport down, got scroll.off=0 (focus=%q)", ps.focusKey)
	}

	// Home/End/PgUp/PgDn scroll smoothly.
	ps.Update(tea.KeyMsg{Type: tea.KeyHome})
	if ps.scroll.off != 0 {
		t.Fatalf("Home scroll.off = %d, want 0", ps.scroll.off)
	}
	ps.Update(tea.KeyMsg{Type: tea.KeyEnd})
	if ps.scroll.off == 0 {
		t.Fatalf("End scroll.off = 0, want > 0")
	}

	// Filter typing supports Ctrl+W (word erase) and Ctrl+U (clear line).
	ps.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	for _, r := range "service card" {
		ps.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	ps.Update(tea.KeyMsg{Type: tea.KeyCtrlW})
	if ps.filter != "service " {
		t.Fatalf("after Ctrl+W filter = %q, want %q", ps.filter, "service ")
	}
	ps.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	if ps.filter != "" {
		t.Fatalf("after Ctrl+U filter = %q, want empty", ps.filter)
	}
	ps.Update(tea.KeyMsg{Type: tea.KeyEsc})

	// Zero-alloc ASCII filter matching on probe cards.
	allocs := testing.AllocsPerRun(50, func() {
		if !probeCardMatchesQuery(cards[0], "svc-0.internal") {
			t.Fatal("expected match")
		}
		if probeCardMatchesQuery(cards[0], "nonexistent-needle") {
			t.Fatal("unexpected match")
		}
	})
	if allocs != 0 {
		t.Errorf("probeCardMatchesQuery ASCII allocated %.0f times, want 0", allocs)
	}
}
