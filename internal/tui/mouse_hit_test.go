package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/andrew-bierman/abacus/internal/core"
)

// manyTasks is the shell on the flat Tasks list with n invented tasks.
func manyTasks(t testing.TB, n, w, h int) tea.Model {
	p := tasksFake()
	dir := t.TempDir() // no state of the machine is read or written
	var m tea.Model = New([]core.Entry{{Module: p, Detection: p.Det}}, WithTheme(asciiTheme()), WithAudit(&memAudit{}), WithFullView(noFullView), WithUI(core.UIConfig{}),
		WithSearchHistory(core.SearchHistory{}), WithSavedFilters(core.SavedFilters{}), WithRecentTrackers(core.RecentTrackers{}),
		WithConfigStore(core.ConfigStore{Path: filepath.Join(dir, "config.json")}), WithTreeState(core.NewTreeState(filepath.Join(dir, "tree.json"))))
	m = sized(m, w, h)
	snap := core.TaskSnapshot{ReadAt: goldenNow}
	for i := range n {
		snap.Issues = append(snap.Issues, core.TaskIssue{ID: fmt.Sprintf("bd-%05d", i), Title: fmt.Sprintf("invented task %d", i), Status: "open", Priority: 2})
	}
	m, _ = m.Update(tasksMsg{report: core.TasksReport{Counts: core.TaskCounts{Total: n, Open: n}}})
	m, _ = m.Update(taskSnapshotMsg{snap: snap})
	m = press(m, "2")
	if tasksSec(m).treeOn() {
		m = press(m, "T")
	}
	return m
}

// cellOf is the column sub starts at in a drawn line, -1 when it is not there.
func cellOf(l, sub string) int {
	i := strings.Index(l, sub)
	if i < 0 {
		return -1
	}
	return lipgloss.Width(l[:i])
}

func click(m tea.Model, x, y int) tea.Model {
	m, _ = m.Update(mouseEv(tea.MouseButtonLeft, x, y))
	return m
}

// Every row on screen is selected by a click on it, after the list has scrolled and after a resize.
func TestClickSelectsTheRowUnderItAfterScrollAndResize(t *testing.T) {
	m := manyTasks(t, 200, 120, 36)
	for range 60 {
		m = press(m, "j")
	}
	for _, size := range [][2]int{{120, 36}, {120, 20}, {80, 24}, {140, 40}} {
		m = sized(m, size[0], size[1])
		ls, clicked := lines(m), 0
		for y, l := range ls {
			i := strings.Index(l, "bd-")
			if x := cellOf(l, "bd-"); x < 0 || x > 6 {
				continue
			}
			want := l[i : i+8]
			c := click(m, cellOf(l, "bd-"), y)
			if got := tasksSec(c).selected; got != want {
				t.Fatalf("%v: a click on row %d (%s) selected %s\n%s", size, y, want, got, strings.Join(ls, "\n"))
			}
			clicked++
		}
		if clicked < 2 {
			t.Fatalf("%v: only %d rows to click", size, clicked)
		}
	}
}

// A title that contains the marker glyph is text, not the selected row.
func TestClickIsNotMisledByATitleWithTheMarkerInIt(t *testing.T) {
	m := manyTasks(t, 1, 120, 36)
	snap := core.TaskSnapshot{ReadAt: goldenNow.Add(1)}
	for i, title := range []string{"one ▸ two", "three > four", "five", "six"} {
		snap.Issues = append(snap.Issues, core.TaskIssue{ID: fmt.Sprintf("bd-%d", i), Title: title, Status: "open", Priority: 2})
	}
	m, _ = m.Update(taskSnapshotMsg{snap: snap})
	for range 4 {
		m = press(m, "j")
	}
	at, _ := selected(m)
	first := ""
	for y, l := range lines(m) {
		if x := cellOf(l, "bd-"); x >= 0 && x < 6 && y < at {
			first = l[strings.Index(l, "bd-"):][:4]
			m = click(m, x, y)
			break
		}
	}
	if got := tasksSec(m).selected; got != first {
		t.Fatalf("clicked %s, selected %s\n%s", first, got, m.View())
	}
}

// On a wide Tasks list with the detail focused, a click on a row selects that row; it does not scroll.
func TestClickOnARowWhileTheDetailHasTheKeys(t *testing.T) {
	m := manyTasks(t, 20, 120, 36)
	m = press(m, "enter")
	at, _ := selected(m)
	want := tasksSec(m).ids()[tasksSec(m).cursor+2]
	m = click(m, 6, at+2)
	if got := tasksSec(m).selected; got != want {
		t.Fatalf("clicked %s, selected %s (detail offset %d)", want, got, tasksSec(m).list.dOff)
	}
}

// The Board puts headings and blank lines between its rows: a click counts rows, not lines.
func TestClickOnABoardRowPastAHeading(t *testing.T) {
	m := sized(load(t, asciiTheme(), nil), 120, 40)
	m = press(m, "1")
	b := secAt(m, 0).(*boardSection)
	rows, n := b.rows(), 0
	for y, l := range lines(m) {
		for i, r := range rows {
			if b.cursor == i || !strings.HasPrefix(r.id, "k:") {
				continue
			}
			task := b.report.Tasks[i-len(b.report.Threads)]
			if at := cellOf(l, firstLine(task.Text)[:8]); at >= 0 && at < 60 {
				m = click(m, at, y)
				if b.selected != r.id {
					t.Fatalf("clicked %s, selected %s\n%s", r.id, b.selected, m.View())
				}
				n++
				m = press(press(m, "k"), "k")
			}
		}
	}
	if n == 0 {
		t.Fatalf("no board task row was found:\n%s", m.View())
	}
}

// What is under the Queues list (attention, queue, history) is not a run: a click there changes nothing.
func TestClickBelowTheRunsSelectsNothing(t *testing.T) {
	m := sized(load(t, asciiTheme(), nil), 120, 40)
	m = press(m, "4")
	q := secAt(m, 3).(*lambeSection)
	was := q.selected
	for y, l := range lines(m) {
		if strings.Contains(l, "Needs attention") {
			m = click(m, 6, y)
			m = click(m, 6, y+1)
			if q.selected != was {
				t.Fatalf("a click under the runs moved the selection from %q to %q\n%s", was, q.selected, m.View())
			}
			return
		}
	}
	t.Fatalf("no attention block:\n%s", m.View())
}

func TestWheelAndClicksOnATooSmallTerminalDoNothing(t *testing.T) {
	m := manyTasks(t, 50, 120, 36)
	m = sized(m, 30, 8)
	was := tasksSec(m).cursor
	for _, b := range []tea.MouseButton{tea.MouseButtonWheelDown, tea.MouseButtonLeft} {
		m, _ = m.Update(mouseEv(b, 5, 3))
	}
	if tasksSec(m).cursor != was {
		t.Fatal("a hidden list moved")
	}
}

// Motion and release reports arrive in floods: they must cost nothing.
func TestMouseMotionAllocatesNothing(t *testing.T) {
	m := manyTasks(t, 500, 120, 36).(*Model)
	for _, a := range []tea.MouseAction{tea.MouseActionMotion, tea.MouseActionRelease} {
		var msg tea.Msg = tea.MouseMsg{X: 10, Y: 10, Action: a, Button: tea.MouseButtonLeft}
		if n := testing.AllocsPerRun(50, func() { m.Update(msg) }); n > 0 {
			t.Errorf("action %v: %.0f allocations", a, n)
		}
	}
}
