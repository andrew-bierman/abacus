package tui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/query"
)

func paste(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: true} }

// textFields are every place that takes text: how to open it and what it holds.
var textFields = []struct {
	name  string
	open  []string
	value func(m tea.Model) string
	multi bool
}{
	{"prompt", []string{":"}, func(m tea.Model) string { return string(prm(m).text) }, false},
	{"search", []string{"ctrl+k"}, func(m tea.Model) string { return string(m.(*Model).search.text) }, false},
	{"tasks filter", []string{"2", "/"}, func(m tea.Model) string { return tasksSec(m).currentQuery().text }, false},
	{"board filter", []string{"1", "/"}, func(m tea.Model) string { return secAt(m, 0).(*boardSection).filter.text }, false},
	{"queues filter", []string{"4", "/"}, func(m tea.Model) string { return secAt(m, 3).(*lambeSection).filter }, false},
	{"agents filter", []string{"5", "/"}, func(m tea.Model) string { return agentsSec(m).query }, false},
	{"filter name", []string{"2", "ctrl+s"}, func(m tea.Model) string { return tasksSec(m).fil.name }, false},
	{"task title", []string{"2", "n"}, func(m tea.Model) string { return tasksSec(m).fields[0].value }, false},
	{"task description", []string{"2", "n", "tab"}, func(m tea.Model) string { return tasksSec(m).fields[1].value }, true},
	{"task comment", []string{"2", "c"}, func(m tea.Model) string { return tasksSec(m).fields[0].value }, true},
	{"task label", []string{"2", "t"}, func(m tea.Model) string { return tasksSec(m).fields[0].value }, false},
}

func openField(t *testing.T, open []string) tea.Model {
	t.Helper()
	m := pm(t, 100, 32)
	if open[len(open)-1] == "ctrl+s" { // there must be a query to save
		tasksSec(m).fil.store = core.SavedFilters{Path: filepath.Join(t.TempDir(), "filters.json")}
		m = press(typeLine(keys(m, "2", "/"), "wire"), "enter")
	}
	return keys(m, open...)
}

func TestAPasteIntoATextFieldIsCleanText(t *testing.T) {
	for _, f := range textFields {
		m := openField(t, f.open)
		m, _ = m.Update(paste("\x1b[31mone\r\ntwo\rthree\tfour\x07\u0085\n"))
		want := "[31mone two three four"
		if f.multi {
			want = "[31mone\ntwo\nthree four\n"
		}
		if got := f.value(m); got != want {
			t.Errorf("%s: %q, want %q", f.name, got, want)
		}
		for i, l := range lines(m) {
			if strings.ContainsAny(l, "\x07\r\t") {
				t.Errorf("%s: a control character is drawn on line %d: %q", f.name, i, l)
			}
		}
	}
}

func TestBackspaceTakesOneWholeCharacter(t *testing.T) {
	const family, flag, accent = "👨\u200d👩\u200d👧", "🇫🇷", "e\u0301"
	for _, f := range textFields {
		if f.multi { // a description keeps no zero-width joiner: typedText cleans it as stored text is
			continue
		}
		m := openField(t, f.open)
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("ab" + accent + flag + family)})
		for _, want := range []string{"ab" + accent + flag, "ab" + accent, "ab", "a", ""} {
			m = press(m, "backspace")
			if got := f.value(m); got != want {
				t.Errorf("%s: after backspace %q, want %q", f.name, got, want)
				break
			}
		}
	}
	for in, want := range map[string]string{"": "", "a\n": "a", "a\nb": "a\n", "\n": "", "\xff": "", "a\xff": "a"} {
		if got := dropLast(in); got != want {
			t.Errorf("dropLast(%q) = %q, want %q", in, got, want)
		}
	}
}

// A whole file pasted into a filter is refused with a reason, and is not kept and drawn on every frame.
func TestAHugePasteIntoAFilterIsBounded(t *testing.T) {
	for _, f := range textFields[1:6] {
		m := openField(t, f.open)
		m, _ = m.Update(paste(strings.Repeat("wide ", 20000)))
		if n := len(f.value(m)); n > query.MaxLen+1 {
			t.Errorf("%s holds %d characters", f.name, n)
		}
	}
	m := openField(t, []string{"2", "/"})
	m, _ = m.Update(paste(strings.Repeat("w", 5000)))
	if tasksSec(m).list.qerr == nil {
		t.Error("the Tasks filter must still say the query is too long")
	}
}

// j held down over a slow connection arrives as one message; it moves as many rows.
func TestHeldMovementKeysAreNotDropped(t *testing.T) {
	m := manyTasks(t, 50, 120, 36)
	m, _ = m.Update(runeKey("jjjj"))
	if c := tasksSec(m).cursor; c != 4 {
		t.Fatalf("jjjj moved to row %d, want 4", c)
	}
	m, _ = m.Update(runeKey("kkj"))
	if c := tasksSec(m).cursor; c != 3 {
		t.Fatalf("kkj moved to row %d, want 3", c)
	}
	m, _ = m.Update(paste("jjj"))
	if c := tasksSec(m).cursor; c != 3 {
		t.Fatalf("a paste moved the selection to %d", c)
	}
	for _, f := range textFields { // in a text field they are letters
		m, _ := openField(t, f.open).Update(runeKey("jjk"))
		if got := f.value(m); got != "jjk" {
			t.Errorf("%s: %q, want jjk", f.name, got)
		}
	}
}

// A y read together with other keys decides nothing, whether it came before or after the question opened.
func TestABurstNeverConfirms(t *testing.T) {
	r := newWSRunner(t)
	m, a, _ := wsLive(t, r, nil, 120, 40)
	layer := func() *wsLayer { return m.(*Model).hosts[0].layer() }
	send := func(k tea.KeyMsg) {
		m2, cmd := m.Update(k)
		m = drive(t, m2, cmd)
	}
	for _, k := range []string{"my", "kmy", "myy", "kmyky"} {
		send(runeKey(k))
		if !layer().modal() {
			t.Fatalf("setup: %q must open the plan", k)
		}
		m = keys(m, "n", "k") // k dismisses the note
	}
	m = press(m, "m")
	for _, k := range []tea.KeyMsg{runeKey("yy"), runeKey("jy"), runeKey("yj"), {Type: tea.KeyRunes, Runes: []rune("y"), Alt: true}, paste("y")} {
		send(k)
		if !layer().modal() {
			m = keys(m, "k", "m")
		}
	}
	if len(r.writes()) != 0 || a.phases() != "" {
		t.Fatalf("a burst ran %v (%s)", r.writes(), a.phases())
	}

	rig := newTasksRig(t) // the same for a task: x reads it again, then asks
	tm, cmd := rig.m.Update(runeKey("xy"))
	if s := tasksSec(tm); s.mode != modeVerify {
		t.Fatalf("setup: x must re-read the task (mode %d)", s.mode)
	}
	tm = run(t, tm, cmd)
	for _, k := range []string{"yy", "jy", "xy"} {
		if tasksSec(tm).mode != modeConfirm {
			t.Fatalf("setup before %q: mode %d", k, tasksSec(tm).mode)
		}
		tm, _ = tm.Update(runeKey(k))
		if md := tasksSec(tm).mode; md == modeBusy {
			t.Fatalf("%q applied the change", k)
		}
	}

	dm := press(newWelcomeRig(t, false).m, "D") // and for the service question in Doctor, S and y in one read
	d := dm.(*Model).doctor
	d.pending, d.loaded, d.report = false, true, serviceDoctor().report
	dm = press(dm, "S")
	if !d.confirmSvc {
		t.Fatal("setup: S did not ask")
	}
	if dm.Update(runeKey("yy")); d.svcBusy {
		t.Fatal("a burst reloaded the service")
	}
	d.confirmSvc = false
	if dm.Update(runeKey("Sy")); d.svcBusy {
		t.Fatal("Sy reloaded the service")
	}
}

func TestABurstActsAsItsKeysWhileBrowsing(t *testing.T) {
	isQuit := func(cmd tea.Cmd) (quit bool) {
		var walk func(tea.Msg)
		walk = func(msg tea.Msg) {
			switch v := msg.(type) {
			case tea.QuitMsg:
				quit = true
			case tea.BatchMsg:
				for _, c := range v {
					if c != nil {
						walk(c())
					}
				}
			}
		}
		if cmd != nil {
			walk(cmd())
		}
		return quit
	}
	m := manyTasks(t, 50, 120, 36)
	x, s := m.(*Model), tasksSec(m)
	m, cmd := m.Update(runeKey("jjqjj"))
	if s.cursor != 2 || !isQuit(cmd) {
		t.Fatalf("jjqjj: row %d, quit %v", s.cursor, isQuit(cmd))
	}
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyHome})
	m, _ = m.Update(runeKey("/task 1"))
	if q := s.currentQuery().text; q != "task 1" || !s.list.typing {
		t.Fatalf("/task 1 typed at once: %q (typing %v)", q, s.list.typing)
	}
	m = keys(m, "esc", "esc")
	m, _ = m.Update(runeKey(":jy"))
	if x.prompt == nil || string(x.prompt.text) != "jy" {
		t.Fatal("the prompt takes the rest as text")
	}
	m = press(m, "esc")
	at := s.cursor
	m, _ = m.Update(runeKey("?jq"))
	if !x.showHelp || s.cursor != at || x.helpOff != 0 {
		t.Fatalf("?jq: help %v, scrolled %d, row %d", x.showHelp, x.helpOff, s.cursor)
	}
	m, _ = m.Update(runeKey("jj"))
	if x.helpOff != 2 {
		t.Fatalf("jj in help scrolled %d", x.helpOff)
	}
	m = press(m, "esc")
	m, _ = m.Update(runeKey("j,jj")) // settings opens: the rest is not for it
	if x.settings == nil || s.cursor != at+1 {
		t.Fatalf("j,jj: settings %v, row %d", x.settings != nil, s.cursor)
	}
	m = press(m, "esc")
	m, _ = m.Update(runeKey("1jj2jj"))
	if x.sel != x.tabIndex("Tasks") || s.cursor != at+3 {
		t.Fatalf("1jj2jj: tab %d, row %d, want row %d", x.sel, s.cursor, at+3)
	}
	m, cmd = m.Update(paste("jq"))
	if s.cursor != at+3 || isQuit(cmd) {
		t.Fatal("a paste acted as keys")
	}
}

// Every command of a burst runs: r on each tab it crosses.
func TestABurstKeepsEveryCommand(t *testing.T) {
	m := monitorKeys(t)
	_, cmd := m.Update(runeKey("jrq"))
	msgs, ok := cmd().(tea.BatchMsg)
	if !ok || len(msgs) != 2 { // the read and the quit; j has none
		t.Fatalf("got %#v", cmd())
	}
	if m.sel != 1 {
		t.Fatalf("j before r moved to %d", m.sel)
	}
	_, isRead := msgs[0]().(monitorMsg)
	_, isQuit := msgs[1]().(tea.QuitMsg)
	if !isRead || !isQuit {
		t.Fatal("the read or the quit was lost")
	}
}

func monitorKeys(t *testing.T) *monitorModel {
	t.Helper()
	rep := core.AgentsReport{Agents: []core.Agent{{ID: "a"}, {ID: "b"}, {ID: "c"}}}
	m := newMonitorModel(func(context.Context) core.AgentsReport { return rep }, time.Second, "", time.Now)
	m.Update(monitorMsg{rep})
	return m
}

func TestPageKeysCrossALongList(t *testing.T) {
	m := manyTasks(t, 500, 120, 36)
	s := tasksSec(m)
	at := func(k tea.KeyType) int {
		m, _ = m.Update(tea.KeyMsg{Type: k})
		m.View()
		return s.cursor
	}
	if c := at(tea.KeyEnd); c != 499 {
		t.Fatalf("end: %d", c)
	}
	if c := at(tea.KeyHome); c != 0 {
		t.Fatalf("home: %d", c)
	}
	onScreen := 0
	for _, l := range lines(m) {
		if x := cellOf(l, "bd-"); x >= 0 && x < 6 {
			onScreen++
		}
	}
	c := at(tea.KeyPgDown)
	if c < 5 || c > onScreen {
		t.Fatalf("pgdown moved %d rows with %d on screen: a page must skip no row", c, onScreen)
	}
	if u := at(tea.KeyPgUp); u != 0 {
		t.Fatalf("pgup: %d", u)
	}
	if s.selected != s.rows()[0].ID {
		t.Fatalf("the selection is %q", s.selected)
	}
	at(tea.KeyEnter) // the detail has the keys now: a page scrolls it and the selection stays
	if at(tea.KeyPgDown); s.cursor != 0 {
		t.Fatal("pgdown moved the list under a focused detail")
	}
}
