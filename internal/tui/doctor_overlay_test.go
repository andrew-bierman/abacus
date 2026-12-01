package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/lambe"
)

func doctorOpen(m tea.Model) bool { return m.(*Model).doctorOpen }

// Doctor is a panel, not a tab: five tabs, no sixth key, and D opens the panel on every tab and
// esc, q or D close it without moving the tab.
func TestDoctorIsAPanelOpenedByDOnEveryTab(t *testing.T) {
	en := entriesFor(fake("a", core.Ready), fake("b", core.Broken))
	var m0 tea.Model = sized(New(en, WithTheme(asciiTheme())), 100, 32)
	m0.(*Model).doctor.seq = 1
	m0, _ = m0.Update(doctorMsg{report: core.DoctorReport(t.Context(), "", en), seq: 1})
	if n := len(m0.(*Model).tabs); n != 5 {
		t.Fatalf("%d tabs, want 5 (Board, Tasks, Leases, Queues, Agents)", n)
	}
	if got := activeTab(press(m0, "6")); got != "Board" {
		t.Errorf("6 moved to %s: there is no sixth tab", got)
	}
	for i, tab := range []string{"Board", "Tasks", "Leases", "Queues", "Agents"} {
		for _, closer := range []string{"esc", "q", "D"} {
			m := press(m0, string(rune('1'+i)))
			m = press(m, "D")
			if !doctorOpen(m) {
				t.Fatalf("%s: D did not open Doctor", tab)
			}
			out := strings.Join(lines(m), "\n")
			for _, want := range []string{"▸ Doctor", "Areas", "Tools", "esc close"} {
				if !strings.Contains(out, want) {
					t.Errorf("%s: panel lacks %q:\n%s", tab, want, out)
				}
			}
			if m2 := press(m, "5"); activeTab(m2) != tab || !doctorOpen(m2) {
				t.Errorf("%s: a digit must not act under the panel", tab)
			}
			m = press(m, closer)
			if doctorOpen(m) || activeTab(m) != tab {
				t.Errorf("%s: %s must close the panel and stay put (tab %s)", tab, closer, activeTab(m))
			}
		}
	}
}

func TestDoctorPanelIsOpenedByThePromptAndBySearch(t *testing.T) {
	m := cmd(pm(t, 100, 32), "doctor")
	if !doctorOpen(m) || activeTab(m) != "Board" {
		t.Errorf(":doctor: open %v, tab %s", doctorOpen(m), activeTab(m))
	}
	m = press(pm(t, 100, 32), "ctrl+k")
	m = typeLine(m, "doc")
	if out := strings.Join(lines(m), "\n"); !strings.Contains(out, "Go to") || !strings.Contains(out, "Doctor") {
		t.Fatalf("search 'doc' offers no Doctor row:\n%s", out)
	}
	for i := 0; i < 30 && !m.(*Model).search.targets[m.(*Model).search.sel].doc; i++ {
		m = press(m, "down")
	}
	m = press(m, "enter")
	if !doctorOpen(m) || m.(*Model).search != nil {
		t.Errorf("enter on the Doctor row: panel open %v, search open %v", doctorOpen(m), m.(*Model).search != nil)
	}
	// a word that is not the start of "doctor" or "health" offers nothing
	m = typeLine(press(pm(t, 100, 32), "ctrl+k"), "task")
	if strings.Contains(strings.Join(lines(m), "\n"), "Go to") {
		t.Error("search 'task' offers Doctor")
	}
}

// A section that is taking text keeps its D.
func TestDCapturedByAFilterIsATypedLetter(t *testing.T) {
	m := press(press(pm(t, 100, 32), "2"), "/")
	m = press(m, "D")
	if doctorOpen(m) {
		t.Error("D opened Doctor while a filter was being typed")
	}
}

// A problem is visible on every tab at every size, in the header: the dot and the count at least.
func TestHealthIndicatorIsInTheHeaderOnEveryTabAtEverySize(t *testing.T) {
	for _, lvl := range []core.HealthLevel{core.HealthOK, core.HealthAttention, core.HealthBlocked} {
		for _, w := range []int{40, 41, 59, 60, 61, 80, 99, 100, 120, 140, 200} {
			for _, k := range []string{"1", "2", "3", "4", "5"} {
				m := press(sized(pm(t, 100, 32), w, 24), k)
				m, _ = m.Update(healthMsg{level: lvl, n: 3})
				h := head(m)
				if !strings.Contains(h, "●") {
					t.Errorf("%s %dx24 tab %s: no indicator in %q", lvl, w, k, h)
				}
				if lvl != core.HealthOK && !strings.Contains(h, "3") {
					t.Errorf("%s %dx24 tab %s: the count is missing in %q", lvl, w, k, h)
				}
			}
		}
	}
	h := head(sized(press(pm(t, 100, 32), "1"), 100, 32))
	if !strings.Contains(h, "3 need attention") {
		t.Errorf("at 100 columns the indicator says it in words: %q", h)
	}
	if h := head(sized(pm(t, 100, 32), 60, 24)); !strings.Contains(h, "need attention") {
		t.Errorf("at 60x24 the words still fit: %q", h)
	}
}

func TestHealthIndicatorIsAbsentUntilReadAndInADemo(t *testing.T) {
	m := sized(New(nil, WithTheme(asciiTheme())), 100, 32)
	if strings.Contains(head(m), "●") {
		t.Errorf("an unread health is drawn: %q", head(m))
	}
	demo := lambe.NewDemo()
	d := New([]core.Entry{{Module: demo, Detection: demo.Detect(t.Context())}}, WithTheme(asciiTheme()))
	if d.healthCmd() != nil {
		t.Error("a demo session reads no health")
	}
}

// The header read is core's overview: a fake with no tracker is a required thing missing.
func TestHealthReadComesFromTheCoreOverview(t *testing.T) {
	m := New(entriesFor(fake("a", core.Ready)), WithTheme(asciiTheme()))
	got, ok := m.healthCmd()().(healthMsg)
	if !ok || got.level != core.HealthBlocked || got.n < 1 {
		t.Errorf("health %+v ok=%v", got, ok)
	}
	m2, _ := m.Update(got)
	if m2.(*Model).health != got {
		t.Error("the read is not applied")
	}
}

// The panel reports into the indicator: a fuller Doctor read updates the dot.
func TestDoctorReportUpdatesTheIndicator(t *testing.T) {
	m := pm(t, 100, 32)
	m = press(m, "D")
	rep := core.Report{Overview: &core.Overview{Ready: true}}
	m, _ = m.Update(doctorMsg{report: rep, seq: m.(*Model).doctor.seq})
	if h := m.(*Model).health; h.level != core.HealthOK {
		t.Errorf("health after a clean report: %+v", h)
	}
}
