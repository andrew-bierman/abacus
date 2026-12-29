package tui

import (
	"context"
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
