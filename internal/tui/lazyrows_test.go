package tui

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/query"
	"github.com/andrew-bierman/abacus/internal/taskview"
)

// lazyRows is renderRows drawn only in part: every line it draws is the line renderRows gives, whatever
// the widths, and the lines outside the span are blank.
func TestLazyRowsDrawTheSameLinesAsRenderRows(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	words := []string{"", "a", "open", "in_progress", "日本語のタスク", "a rather long title that has to be cut", "tab\there", "e\u0301tat", "🚀 go"}
	tb := table{cols: []column{{min: 4, max: 9, prio: 0}, {min: 3, prio: 1}, {min: 6, max: 6, prio: 3}, {min: 3, max: 12, prio: 2, right: true}}, gap: 2}
	for _, th := range []Theme{asciiTheme().WithASCII(true), colorTheme()} {
		for round := 0; round < 60; round++ {
			n := rnd.Intn(12)
			text := make([][]string, n)
			for i := range text {
				for range tb.cols {
					text[i] = append(text[i], words[rnd.Intn(len(words))])
				}
			}
			cells := func(i int, selected bool) []string {
				out := []string{"● " + san(text[i][0])}
				for _, c := range text[i][1:] {
					out = append(out, san(c))
				}
				if !selected {
					out[3] = th.Text(KindWarn, out[3])
				}
				return out
			}
			var styled, plain [][]string
			for i := range text {
				styled, plain = append(styled, cells(i, false)), append(plain, cells(i, true))
			}
			cursor, iw := rnd.Intn(n+2)-1, 1+rnd.Intn(60)
			want := renderRows(th, tb, iw, styled, plain, cursor)
			rows := lazyRows{tb: tb, cursor: cursor, cells: cells, raw: func(i, c int) (string, int) {
				if c == 0 {
					return text[i][0], 2
				}
				return text[i][c], 0
			}}
			lo, hi := rnd.Intn(n+3)-1, rnd.Intn(n+3)
			got := make([]string, n)
			rows.draw(th, iw, got, lo, hi)
			for i := range got {
				w := ""
				if i >= lo && i < hi {
					w = want[i]
				}
				if got[i] != w {
					t.Fatalf("round %d, %d cells, line %d of [%d,%d):\n got %q\nwant %q", round, iw, i, lo, hi, got[i], w)
				}
			}
		}
	}
}

// surelyFits may say no to a line that fits, never yes to one that does not.
func TestSurelyFitsNeverPassesALineThatIsTooWide(t *testing.T) {
	for r := rune(0x80); r < 0x20000; r++ {
		if oneCell(r) && ansi.StringWidth(string(r)) != 1 {
			t.Errorf("%q is counted as one cell and is %d", r, ansi.StringWidth(string(r)))
		}
	}
	th := colorTheme()
	parts := []string{"a", "word ", "│", "────", "●", "▸", "日本", "🚀", "👩\u200d🚀", "e\u0301", "#\ufe0f\u20e3", "\u2500\ufe0f", "🇫🇷", "\xff", "\x1b", "\x1b[", "\x1b[31", "\x1b]0;t\x07", th.Text(KindOK, "ok"), th.Selected.Render("日 sel")}
	rnd := rand.New(rand.NewSource(1))
	for range 20000 {
		var b strings.Builder
		for range rnd.Intn(8) {
			b.WriteString(parts[rnd.Intn(len(parts))])
		}
		s := b.String()
		for w := 1; w < 24; w++ {
			if surelyFits(s, w) && ansi.StringWidth(s) > w {
				t.Fatalf("%q is %d cells and was passed for %d", s, ansi.StringWidth(s), w)
			}
		}
	}
	// and it does say yes to what a frame is made of, or it saves nothing
	line := th.Border.Render("│") + " " + th.Text(KindOK, "●") + " running " + th.Border.Render("│")
	if !surelyFits(line, ansi.StringWidth(line)) {
		t.Error("an ordinary panel line is measured again")
	}
}

// shortHelp is what dropping one hint at a time and drawing the rest again gives, at every width.
func TestShortHelpKeepsTheMostHintsThatFit(t *testing.T) {
	reference := func(h help.Model, bs []key.Binding, w int) string {
		bs = slices.DeleteFunc(slices.Clone(bs), func(b key.Binding) bool { return !b.Enabled() })
		tail := " " + h.Styles.Ellipsis.Inline(true).Render(h.Ellipsis)
		if s := h.ShortHelpView(bs); lipgloss.Width(s) <= w {
			return s
		}
		for n := len(bs) - 1; n >= 0; n-- {
			if s := h.ShortHelpView(bs[:n]) + tail; lipgloss.Width(s) <= w {
				return s
			}
		}
		return ""
	}
	off := keyReload
	off.SetEnabled(false)
	for _, th := range []Theme{asciiTheme().WithASCII(true), colorTheme()} {
		h := newHelp(th)
		for _, bs := range [][]key.Binding{nil, {off}, {keyHelp}, {off, keyHelp, keyQuit, off, keyNext, keyPrompt, keyUp, keyDown, keyColumn, keyGroup, off}} {
			for w := 0; w < 140; w++ {
				if got, want := shortHelp(h, bs, w), reference(h, bs, w); got != want {
					t.Fatalf("%d hints in %d cells:\n got %q\nwant %q", len(bs), w, got, want)
				}
			}
		}
	}
}

// The kept board follows everything it is built from: the snapshot, the query, the grouping and the fold.
func TestKanbanBoardIsBuiltOnceAndFollowsItsInputs(t *testing.T) {
	s := perfTasksView(t, perfModel(t, asciiTheme()), viewKanban)
	fresh := func() core.KanbanReport {
		return s.list.view.Board(taskview.BoardOptions{Query: s.currentQuery().q, Group: s.kb.group, ShowClosed: s.kb.showClosed})
	}
	check := func(what string) {
		t.Helper()
		if got, want := fmt.Sprintf("%+v", s.board()), fmt.Sprintf("%+v", fresh()); got != want {
			t.Errorf("after %s the board is out of date:\n got %s\nwant %s", what, got, want)
		}
	}
	if a, b := s.board(), s.board(); &a.Columns[0] != &b.Columns[0] {
		t.Error("the board was built twice for one state")
	}
	check("the first draw")
	s.kb.showClosed = true
	check("showing closed")
	s.kb.group = taskview.GroupPriority
	check("grouping")
	for _, text := range []string{"priority:1", "priority:2", "status:open", ""} {
		q, err := query.Parse(text)
		if err != nil {
			t.Fatal(err)
		}
		s.applyFilter(text, q)
		check("the query " + text)
	}
	s.setSnapshot(bigSnapshot(30))
	check("a new snapshot")
}

// The kept agent list follows the report, the filters and the sort, and orders ties as core gave them.
func TestVisibleAgentsFollowTheReportFiltersAndSort(t *testing.T) {
	s := perfTab(t, perfModel(t, asciiTheme()), "Agents").(*agentsSection)
	s.report = bigAgents(60)
	order := map[string]func(a, b core.Agent) int{
		"attention": func(a, b core.Agent) int { return 0 },
		"recent":    func(a, b core.Agent) int { return b.Last().Compare(a.Last()) },
		"harness":   func(a, b core.Agent) int { return strings.Compare(a.Harness, b.Harness) },
		"repo":      func(a, b core.Agent) int { return strings.Compare(a.Repo, b.Repo) },
	}
	check := func(what string) {
		t.Helper()
		l := core.FilterAgents(s.report.Agents, core.AgentFilter{Harness: s.harness, State: s.state, Query: s.query})
		slices.SortStableFunc(l, order[agentSorts[s.sortKey]])
		want := make([]string, len(l))
		for i, a := range l {
			want[i] = a.ID
		}
		if got := s.ids(); !slices.Equal(got, want) {
			t.Errorf("after %s:\n got %v\nwant %v", what, got, want)
		}
	}
	if a, b := s.visible(), s.visible(); &a[0] != &b[0] {
		t.Error("the list was built twice for one state")
	}
	for range agentSorts {
		check("sort " + agentSorts[s.sortKey])
		s.sortKey = (s.sortKey + 1) % len(agentSorts)
	}
	s.state = core.AgentRunning
	check("a state filter")
	s.harness = core.HarnessCodex
	check("a harness filter")
	s.state, s.harness, s.query = "", "", "job 1"
	check("a search")
	s.query = ""
	check("clearing the search")
	next := bigAgents(60) // a read of the same length
	slices.Reverse(next.Agents)
	s.report = next
	check("a new read")
	s.report.Agents = nil
	check("a read with nobody")
}

// Asking about every agent at once and one at a time give the same workspace items: the agents whose
// name nobody else has.
func TestAgentWorkspaceItemsAreTheUniquelyNamedAgents(t *testing.T) {
	s := &agentsSection{report: core.AgentsReport{Agents: []core.Agent{
		{ID: "1", Repo: "solo"}, {ID: "2", Repo: "shared"}, {ID: "3", Repo: "other", Worktree: "shared"},
		{ID: "4"}, {ID: "5", Repo: "not a valid id"}, {ID: "6", Repo: "shared-too", Worktree: "tree"},
	}}}
	var one, names []string
	for _, a := range s.report.Agents {
		if it, ok := s.uniqueItem(a); ok {
			one = append(one, it.ID)
		}
	}
	for _, it := range s.wsItems() {
		names = append(names, it.ID)
	}
	if want := []string{"solo", "tree"}; !slices.Equal(one, want) || !slices.Equal(names, want) {
		t.Errorf("one at a time %v, all at once %v, want %v", one, names, want)
	}
}
