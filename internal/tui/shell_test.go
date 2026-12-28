package tui

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
	"github.com/andrew-bierman/abacus/internal/demo"
	"github.com/andrew-bierman/abacus/internal/lambe"
)

func fake(id string, st core.State) *modtest.Fake {
	return &modtest.Fake{IDStr: id, Det: core.Detection{State: st, Detail: id + " detail"}}
}

func entriesFor(mods ...*modtest.Fake) []core.Entry {
	var out []core.Entry
	for _, f := range mods {
		out = append(out, core.Entry{Module: f, Detection: f.Det})
	}
	return out
}

func asciiTheme() Theme { return NewTheme(rendererFor(termenv.Ascii, true)).WithASCII(glyphASCII) }

// glyphASCII makes asciiTheme (so every scenario builder) draw plain ASCII glyphs; only the serial
// ASCII property tests turn it on, and they turn it off again.
var glyphASCII bool

func sized(m tea.Model, w, h int) tea.Model {
	m, _ = m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return m
}

func press(m tea.Model, k string) tea.Model {
	var msg tea.KeyMsg
	switch k {
	case "tab":
		msg = tea.KeyMsg{Type: tea.KeyTab}
	case "shift+tab":
		msg = tea.KeyMsg{Type: tea.KeyShiftTab}
	case "enter":
		msg = tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		msg = tea.KeyMsg{Type: tea.KeyEsc}
	case "backspace":
		msg = tea.KeyMsg{Type: tea.KeyBackspace}
	case "ctrl+d":
		msg = tea.KeyMsg{Type: tea.KeyCtrlD}
	case "ctrl+k":
		msg = tea.KeyMsg{Type: tea.KeyCtrlK}
	case "ctrl+p":
		msg = tea.KeyMsg{Type: tea.KeyCtrlP}
	case "ctrl+n":
		msg = tea.KeyMsg{Type: tea.KeyCtrlN}
	case "ctrl+u":
		msg = tea.KeyMsg{Type: tea.KeyCtrlU}
	case "ctrl+s":
		msg = tea.KeyMsg{Type: tea.KeyCtrlS}
	case "ctrl+o":
		msg = tea.KeyMsg{Type: tea.KeyCtrlO}
	case "up":
		msg = tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		msg = tea.KeyMsg{Type: tea.KeyDown}
	case "pgdown":
		msg = tea.KeyMsg{Type: tea.KeyPgDown}
	case " ":
		msg = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
	default:
		msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
	}
	m, _ = m.Update(msg)
	return m
}

func lines(m tea.Model) []string { return strings.Split(m.View(), "\n") }

func TestHelpOverlayTogglesAndFooterIsGeneratedFromBindings(t *testing.T) {
	var m tea.Model = New(entriesFor(fake("a", core.Ready)), WithTheme(asciiTheme()))
	m = sized(m, 100, 20)
	foot := lines(m)[len(lines(m))-1]
	for _, want := range []string{"? help", "q quit", "tab"} {
		if !strings.Contains(foot, want) {
			t.Errorf("footer %q missing %q", foot, want)
		}
	}
	m = press(m, "?")
	for _, want := range []string{"Keys", "next tab", "jump", "quit"} {
		if !strings.Contains(m.View(), want) {
			t.Errorf("help overlay missing %q:\n%s", want, m.View())
		}
	}
	m = press(m, "esc")
	if strings.Contains(m.View(), "jump") {
		t.Fatal("esc must close the overlay")
	}
	m = press(m, "?")
	m = press(m, "?")
	if strings.Contains(m.View(), "jump") {
		t.Fatal("? must toggle the overlay")
	}
}

func TestFilterModeCapturesGlobalKeys(t *testing.T) {
	demo := lambe.NewDemo()
	var m tea.Model = New([]core.Entry{{Module: demo, Detection: demo.Detect(context.Background())}}, WithTheme(asciiTheme()))
	m = sized(m, 100, 20)
	v, _ := demo.Read(context.Background())
	m, _ = m.Update(lambeViewMsg{view: v})
	m = press(m, "4") // Queues
	m = press(m, "/")
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	if cmd != nil {
		t.Fatal("q while typing a filter must not quit")
	}
	if f := lines(m)[len(lines(m))-1]; !strings.Contains(f, "ctrl+c quit") || strings.Contains(f, "q quit") || strings.Contains(f, "? help") {
		t.Fatalf("the footer must offer only the quit that works while typing (ctrl+c), got %q", f)
	}
	m = press(m, "2")
	if !strings.Contains(lines(m)[0], "[Queues]") || !strings.Contains(m.View(), "/q2") {
		t.Fatalf("digits must go to the filter, not switch tabs:\n%s", m.View())
	}
	m = press(m, "esc")
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	if cmd == nil {
		t.Fatal("q quits again once the filter is closed")
	}
}

func TestDoctorTabLoadsOnFirstSelectionFromTheTypedReport(t *testing.T) {
	a := fake("a", core.Ready)
	a.Checks = []core.Check{{Name: "bin", Status: core.StatusOK, Detail: "found"}, {Name: "hub", Status: core.StatusFail, Detail: "down", Fix: "restart it"}}
	var m tea.Model = New(entriesFor(a, fake("b", core.Broken)), WithTheme(asciiTheme()))
	m = sized(m, 100, 60)
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("D")}) // Doctor
	m = run(t, m, cmd)
	v := m.View()
	for _, want := range []string{"Fake a", "(ok)", "bin", "(fail)", "hub", "restart it", "(needs attention)", "Fake b"} {
		if !strings.Contains(v, want) {
			t.Errorf("doctor view missing %q:\n%s", want, v)
		}
	}
}

func TestDegenerateSizesNeverPanicAndKeepHeaderAndFooter(t *testing.T) {
	demo := lambe.NewDemo()
	en := []core.Entry{{Module: demo, Detection: demo.Detect(context.Background())}, {Module: fake("g", core.Ready), Detection: core.Detection{State: core.Ready}}}
	for _, size := range [][2]int{{0, 0}, {1, 1}, {3, 2}, {10, 3}, {40, 10}, {40, 30}, {99, 12}, {100, 12}, {200, 60}} {
		var m tea.Model = New(en, WithTheme(asciiTheme()))
		m = sized(m, size[0], size[1])
		v, _ := demo.Read(context.Background())
		m, _ = m.Update(lambeViewMsg{view: v})
		for _, k := range []string{"", "?", "esc", "tab", "enter"} {
			if k != "" {
				m = press(m, k)
			}
			out := lines(m)
			if size[1] > 1 && len(out) > size[1] {
				t.Fatalf("%v after %q: %d lines", size, k, len(out))
			}
			for _, l := range out {
				if size[0] > 0 && lipgloss.Width(l) > size[0] {
					t.Fatalf("%v after %q: %q is %d wide", size, k, l, lipgloss.Width(l))
				}
			}
		}
	}
}

func TestActiveTabIsMarkedEvenWithoutColor(t *testing.T) {
	var m tea.Model = New(nil, WithTheme(asciiTheme()))
	m = sized(m, 100, 20)
	if h := lines(m)[0]; !strings.Contains(h, "[Board]") || strings.Contains(h, "[Tasks]") {
		t.Fatalf("header %q", h)
	}
	m = press(m, "tab")
	if h := lines(m)[0]; !strings.Contains(h, "[Tasks]") {
		t.Fatalf("header %q", h)
	}
}

func TestTooSmallBodyReplacesOnlyTheBody(t *testing.T) {
	for _, tc := range []struct {
		w, h  int
		small bool
	}{{40, 12, false}, {100, 12, false}, {39, 30, true}, {40, 11, true}, {100, 11, true}, {60, 5, true}} {
		var m tea.Model = New(entriesFor(fake("a", core.Ready)), WithTheme(asciiTheme()))
		m = sized(m, tc.w, tc.h)
		out := lines(m)
		got := strings.Contains(m.View(), "Terminal too small")
		if got != tc.small {
			t.Fatalf("%dx%d: too-small message shown = %v, want %v:\n%s", tc.w, tc.h, got, tc.small, m.View())
		}
		if !tc.small {
			continue
		}
		if tc.w >= 40 && tc.h >= 3 {
			if !strings.Contains(out[0], "Board") || !strings.Contains(out[len(out)-1], "? help") {
				t.Errorf("%dx%d: chrome must stay around the message:\n%s", tc.w, tc.h, m.View())
			}
		}
		if tc.w >= 40 && tc.h >= 6 && !strings.Contains(m.View(), "40x12") {
			t.Errorf("%dx%d: the message must say what is needed:\n%s", tc.w, tc.h, m.View())
		}
	}
}

func TestTooSmallNamesNoTool(t *testing.T) {
	var m tea.Model = New(entriesFor(fake("a", core.Ready)), WithTheme(asciiTheme()))
	m = sized(m, 39, 30)
	for _, bad := range toolNames {
		if strings.Contains(m.View(), bad) {
			t.Errorf("too-small screen names %q:\n%s", bad, m.View())
		}
	}
}

func TestHelpOverlayIsAFocusedPanelWhenItFits(t *testing.T) {
	var m tea.Model = New(entriesFor(fake("a", core.Ready)), WithTheme(asciiTheme()))
	m = sized(m, 100, 30)
	m = press(m, "?")
	out := lines(m)
	if !strings.Contains(out[2], "╭─ ▸ Keys") {
		t.Fatalf("help must be a framed, focused panel under the header:\n%s", m.View())
	}
	cell := func(l, sub string) int { return lipgloss.Width(l[:strings.Index(l, sub)]) }
	var key, desc int
	for _, l := range out {
		if strings.HasPrefix(l, "│") && strings.Contains(l, "next tab") {
			key, desc = cell(l, "tab/→"), cell(l, "next tab")
		}
	}
	if key == 0 || desc-key != 14 {
		t.Fatalf("keys and descriptions must stay in aligned columns (key at %d, desc at %d):\n%s", key, desc, m.View())
	}
}

func TestHelpOverlayDropsItsFrameRatherThanLoseRowsWhenShort(t *testing.T) {
	var m tea.Model = New(entriesFor(fake("a", core.Ready)), WithTheme(asciiTheme()))
	m = sized(m, 100, 18) // body of 16 rows: the help text needs 14 or 15, a frame would need 2 more
	m = press(m, "?")
	if strings.Contains(m.View(), "╭") || !strings.Contains(m.View(), "quit") {
		t.Fatalf("a short help overlay must stay a plain list:\n%s", m.View())
	}
}

func TestTooSmallBodyWinsOverTheHelpOverlay(t *testing.T) {
	for _, size := range [][2]int{{39, 30}, {100, 11}} {
		var m tea.Model = New(entriesFor(fake("a", core.Ready)), WithTheme(asciiTheme()))
		m = sized(m, size[0], size[1])
		m = press(m, "?")
		if !strings.Contains(m.View(), "Terminal too small") || strings.Contains(m.View(), "Keys") {
			t.Fatalf("%v: the too-small message must stay in charge:\n%s", size, m.View())
		}
	}
}

// The overlay is framed exactly when the whole text fits inside a frame, and otherwise a plain list
// that keeps every key row. Scan the heights so the boundary itself is pinned, not just two points.
func TestHelpOverlayFrameBoundaryIsExact(t *testing.T) {
	build := func(h int) string {
		var m tea.Model = New(entriesFor(fake("a", core.Ready)), WithTheme(asciiTheme()))
		m = sized(m, 100, h)
		return press(m, "?").View()
	}
	framedFrom := -1
	for h := hMin; h <= 40; h++ {
		v := build(h)
		framed := strings.Contains(v, "╭")
		if framed && framedFrom < 0 {
			framedFrom = h
		}
		if framedFrom >= 0 && !framed {
			t.Fatalf("height %d lost the frame it had at %d:\n%s", h, framedFrom, v)
		}
		if framed && (!strings.Contains(v, "? or esc closes") || !strings.Contains(v, "╰")) {
			t.Fatalf("height %d: a framed overlay must be whole:\n%s", h, v)
		}
		if !framed && !strings.Contains(v, "jump to tab") {
			t.Fatalf("height %d: a plain overlay must keep its key rows:\n%s", h, v)
		}
	}
	if framedFrom < 0 {
		t.Fatal("the overlay is never framed")
	}
	// One row short of the frame, the plain list has already lost its hint row: that is why the
	// frame waits for the full text instead of clipping it.
	if framedFrom > hMin && strings.Contains(build(framedFrom-1), "? or esc closes") {
		t.Fatalf("the plain list at %d should not fit its hint, so the frame could have started earlier", framedFrom-1)
	}
}

// A demo session changes nothing, so it records nothing: its audit never reaches the real state dir.
func TestDemoSessionDoesNotWriteTheRealAuditLog(t *testing.T) {
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	a := auditFor([]core.Entry{{Module: demo.NewTasks(), Detection: core.Detection{State: core.Ready}}})
	if err := a.Record(core.AuditEntry{}); err != nil {
		t.Fatal(err)
	}
	if files, _ := filepath.Glob(filepath.Join(state, "*", "*")); len(files) != 0 {
		t.Fatalf("a demo audit wrote %v", files)
	}
	// A real session still audits to the state dir.
	real := auditFor([]core.Entry{{Module: fake("a", core.Ready), Detection: core.Detection{State: core.Ready}}})
	if _, discards := real.(discardAudit); discards {
		t.Fatal("a real session must keep its audit")
	}
}

// Help rows can be indented or framed, and the key column is padded.
func normalizedHelpRows(lines []string) []string {
	rows := make([]string, len(lines))
	for i, line := range lines {
		rows[i] = strings.Join(strings.Fields(strings.Trim(line, " │")), " ")
	}
	return rows
}

func bindingHelpRow(b key.Binding) string {
	h := b.Help()
	return strings.Join(strings.Fields(h.Key+" "+h.Desc), " ")
}

func checkHelpRow(t *testing.T, rows []string, b key.Binding, present bool) {
	t.Helper()
	row := bindingHelpRow(b)
	if got := slices.Contains(rows, row); got != present {
		t.Errorf("help row %q present = %v, want %v in %q", row, got, present, rows)
	}
}

// Compare complete rows within each group. The same key can describe different
// actions in different views, or appear again in the command list.
func TestHelpOverlayListsEveryBoundKeyViewFirst(t *testing.T) {
	check := func(t *testing.T, m *Model, name string) []string {
		t.Helper()
		// Format widely without resizing the model, so stacked bindings stay eligible.
		rows := normalizedHelpRows(m.overlayLines(120, 1))
		heading := []string{"Keys", "", name + " keys"}
		everywhere := slices.Index(rows, "Everywhere")
		if everywhere < len(heading) || !slices.Equal(rows[:len(heading)], heading) {
			t.Fatalf("expected %s keys first, then Everywhere:\n%s", name, strings.Join(rows, "\n"))
		}
		own, global := rows[len(heading):everywhere], rows[everywhere+1:]
		if end := slices.Index(global, ""); end >= 0 {
			global = global[:end]
		}
		assertRows := func(group string, got []string, groups ...[]key.Binding) {
			t.Helper()
			var want []string
			for _, bindings := range groups {
				for _, b := range bindings {
					if b.Enabled() {
						want = append(want, bindingHelpRow(b))
					}
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s rows:\n got %q\nwant %q", group, got, want)
			}
		}
		assertRows(name, own, m.sectionBindings(), m.describeKeys())
		assertRows("Everywhere", global, m.FullHelp()[1])
		return own
	}

	m := pm(t, 120, 60).(*Model)
	for i, tab := range m.tabs {
		t.Run(tab.name, func(t *testing.T) {
			press(m, string(rune('1'+i)))
			s, tasks := inner(m.active()).(*tasksSection)
			if !tasks {
				check(t, m, tab.name)
				return
			}

			if !s.treeOn() {
				t.Fatal("Tasks fixture must open in Tree mode")
			}
			check(t, m, "Tasks Tree")
			press(m, "T")
			if s.treeOn() {
				t.Fatal("T must switch Tasks to flat List mode")
			}
			for _, view := range taskViews {
				s.showView(view.id)
				name := tab.name + " " + view.name
				rows := check(t, m, name)
				if view.id != viewGraph {
					continue
				}
				checkHelpRow(t, rows, keyDepth, true)
				checkHelpRow(t, rows, keySibling, true)
				checkHelpRow(t, rows, keyLayer, false)
				press(m, "g")
				whole := check(t, m, name)
				checkHelpRow(t, whole, keyDepth, false)
				checkHelpRow(t, whole, keySibling, false)
				checkHelpRow(t, whole, keyLayer, true)
			}
		})
	}

	t.Run("stacked Board", func(t *testing.T) {
		m := pm(t, 60, 40).(*Model)
		list := check(t, m, "Board")
		checkHelpRow(t, list, keyEnter, true)
		checkHelpRow(t, list, keyBack, false)
		press(m, "enter")
		detail := check(t, m, "Board")
		checkHelpRow(t, detail, keyEnter, false)
		checkHelpRow(t, detail, keyBack, true)
	})
	t.Run("Leases workspace placement", func(t *testing.T) {
		m, _, _ := wsLive(t, newWSRunner(t), nil, 120, 60)
		placed := check(t, m.(*Model), "Leases")
		checkHelpRow(t, placed, keyFocus, true)
		checkHelpRow(t, placed, keyWork, true)
		m = press(m, "down")
		unplaced := check(t, m.(*Model), "Leases")
		checkHelpRow(t, unplaced, keyFocus, false)
		checkHelpRow(t, unplaced, keyWork, true)
	})
}

func TestHelpOverlayReopensForTheCurrentTasksView(t *testing.T) {
	m := keys(pm(t, 120, 60), "2", "?")
	tree := normalizedHelpRows(lines(m))
	if !slices.Contains(tree, "Tasks Tree keys") {
		t.Fatalf("expected Tree help:\n%s", m.View())
	}
	checkHelpRow(t, tree, keyFold, true)
	m = press(m, "esc")
	if strings.Contains(m.View(), "Tasks Tree keys") {
		t.Fatalf("esc must dismiss Tree help:\n%s", m.View())
	}

	m = keys(m, "g", "?")
	graph := normalizedHelpRows(lines(m))
	if !slices.Contains(graph, "Tasks Graph keys") || slices.Contains(graph, "Tasks Tree keys") {
		t.Fatalf("reopened help must show the Graph heading:\n%s", m.View())
	}
	checkHelpRow(t, graph, keyDepth, true)
	checkHelpRow(t, graph, keySibling, true)
	checkHelpRow(t, graph, keyFold, false)
}

func TestHelpOverlayStartsWithViewKeysAndScrollsToCommands(t *testing.T) {
	board := pm(t, 80, hMin).(*Model)
	closed := board.View()
	want := []string{"Keys", "", "Board keys"}
	wantLen := len(want) + 3
	for _, b := range board.sectionBindings() {
		if b.Enabled() {
			want = append(want, bindingHelpRow(b))
			if len(want) == wantLen {
				break
			}
		}
	}
	if len(want) != wantLen {
		t.Fatal("compact Board fixture must expose at least three shortcuts")
	}

	m := press(board, "?")
	opened := m.View()
	rows := normalizedHelpRows(lines(m))
	first := slices.Index(rows, "Keys")
	if first < 0 || len(rows)-first < len(want) || !slices.Equal(rows[first:first+len(want)], want) {
		t.Fatalf("expected Board shortcuts at the top of compact help:\n%s", opened)
	}

	seen := map[string]bool{}
	for range 80 {
		for _, row := range normalizedHelpRows(lines(m)) {
			seen[row] = true
		}
		if !strings.Contains(footer(m), "?/esc close") {
			t.Fatalf("help must show the close hint while scrolling:\n%s", m.View())
		}
		if seen["? or esc closes"] {
			break
		}
		m = press(m, "down")
	}
	for _, row := range []string{"Everywhere", bindingHelpRow(keyQuit), "Commands (after :, tab completes)", "Tasks views list tree kanban graph insights", "? or esc closes"} {
		if !seen[row] {
			t.Errorf("scrolling did not reach %q", row)
		}
	}

	m = press(m, "esc")
	if m.View() != closed {
		t.Fatalf("esc must restore the Board view:\n%s", m.View())
	}
	m = press(m, "?")
	if m.View() != opened {
		t.Fatalf("reopening help must show the first rows again:\n%s", m.View())
	}
	m = press(m, "?")
	if m.View() != closed {
		t.Fatalf("? must restore the Board view:\n%s", m.View())
	}
}

func helpGroups(t *testing.T, view, name string) (local, global []string) {
	t.Helper()
	rows := normalizedHelpRows(strings.Split(view, "\n"))
	start, everywhere := slices.Index(rows, name+" keys"), slices.Index(rows, "Everywhere")
	if start < 0 || everywhere <= start {
		t.Fatalf("%s: expected view keys before Everywhere:\n%s", name, view)
	}
	global = rows[everywhere+1:]
	// Notes and prompt commands are separated from the global keys by a blank line.
	end := slices.Index(global, "")
	if end < 0 {
		t.Fatalf("%s: missing the end of the global key group:\n%s", name, view)
	}
	return rows[start+1 : everywhere], global[:end]
}

func assertHelpRow(t *testing.T, name, group string, rows []string, row string, want bool) {
	t.Helper()
	if got := slices.Contains(rows, row); got != want {
		if want {
			t.Errorf("%s: missing %s row %q in %q", name, group, row, rows)
		} else {
			t.Errorf("%s: unexpected %s row %q in %q", name, group, row, rows)
		}
	}
}

func assertGlobalHelpRows(t *testing.T, m *Model, name string, rows []string) {
	t.Helper()
	for _, b := range []key.Binding{keyPrompt, keyDoctor, keyOpenSettings, keyHelp, keyQuit} {

		checkHelpRow(t, rows, b, true)
	}
	jump := keyJump.Help()
	jump.Key = "1-" + strconv.Itoa(len(m.tabs))
	demo := m.demoKey()
	for _, entry := range []struct {
		help key.Help
		show bool
	}{
		{keyNext.Help(), len(m.tabs) > 1},
		{keyPrev.Help(), len(m.tabs) > 1},
		{jump, len(m.tabs) > 1},
		{keySearch.Help(), !m.ui.ViewHidden("search")},
		{demo.Help(), demo.Enabled()},
	} {
		assertHelpRow(t, name, "global", rows, entry.help.Key+" "+entry.help.Desc, entry.show)
	}
}

func TestHelpOverlayFollowsActiveView(t *testing.T) {
	// Below the split-pane width, Board offers Enter to open details.
	m := pm(t, 80, 40).(*Model)
	press(m, "?")
	local, global := helpGroups(t, m.View(), "Board")

	assertHelpRow(t, "Board", "local", local, "enter details", true)
	assertHelpRow(t, "Board", "global", global, "q quit", true)

	press(m, "esc")
	press(m, "2")
	press(m, "V")
	press(m, "?")
	local, global = helpGroups(t, m.View(), "Tasks Insights")

	assertHelpRow(t, "Tasks Insights", "local", local, "enter open task", true)
	assertHelpRow(t, "Tasks Insights", "local", local, "enter details", false)
	assertHelpRow(t, "Tasks Insights", "global", global, "q quit", true)
}

type helpWithoutLocalBindings struct{ *notConnectedSection }

func (*helpWithoutLocalBindings) Bindings() []key.Binding {
	disabled := keyEnter
	disabled.SetEnabled(false)
	return []key.Binding{disabled}
}

func TestHelpOverlayShowsGlobalRowsWithoutLocalBindings(t *testing.T) {
	for _, tc := range []struct {
		name string
		tabs int
		ui   core.UIConfig
		demo func() []core.Entry
	}{
		{
			name: "single tab with hidden search",
			tabs: 1,
			ui: core.UIConfig{
				HiddenTabs:  []string{"tasks", "leases", "queues", "agents", "factory"},
				HiddenViews: []string{"search"},
			},
		},
		{
			name: "two tabs with a demo destination",
			tabs: 2,
			ui:   core.UIConfig{HiddenTabs: []string{"leases", "queues", "agents", "factory"}},
			demo: func() []core.Entry { return entriesFor(fake("demo", core.Ready)) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New(nil, WithTheme(asciiTheme()), WithUI(tc.ui), WithSessions(tc.demo, nil))
			if len(m.tabs) != tc.tabs {
				t.Fatalf("fixture has %d tabs, want %d", len(m.tabs), tc.tabs)
			}
			m.tabs[0].sec = &helpWithoutLocalBindings{newNotConnectedSection(core.Header{}, nil)}
			sized(m, 80, 40)
			local, global := helpGroups(t, press(m, "?").View(), "Board")
			if len(local) != 0 {
				t.Errorf("Board: expected no local rows, got %q", local)
			}
			assertGlobalHelpRows(t, m, "Board", global)
		})
	}
}

func TestHelpOverlayScrollsToGlobalRowsAndResetsOnReopen(t *testing.T) {
	m := pm(t, 40, 12)
	first := press(m, "?").View()
	rows := normalizedHelpRows(lines(m))
	assertHelpRow(t, "Board", "local", rows, "enter details", true)
	assertHelpRow(t, "Board", "global", rows, "Everywhere", false)

	reached := false
	for range 20 {
		rows = normalizedHelpRows(lines(press(m, "down")))
		if slices.Contains(rows, "Everywhere") && slices.Contains(rows, "tab/→ next tab") {
			reached = true
			break
		}
	}
	if !reached {
		t.Fatalf("Board: scrolling never showed Everywhere with the full next-tab row:\n%s", m.View())
	}
	if rows := normalizedHelpRows(lines(press(m, "esc"))); slices.Contains(rows, "Keys") || slices.Contains(rows, "Everywhere") {
		t.Fatalf("Esc did not dismiss help:\n%s", m.View())
	}
	if reopened := press(m, "?").View(); reopened != first {
		t.Fatalf("reopened help did not reset its viewport:\n%s\nwant:\n%s", reopened, first)
	}
	if rows := normalizedHelpRows(lines(press(m, "?"))); slices.Contains(rows, "Keys") {
		t.Fatalf("? did not dismiss help:\n%s", m.View())
	}
}
