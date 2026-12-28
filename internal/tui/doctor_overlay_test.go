package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/lambe"
)

func doctorOpen(m tea.Model) bool { return m.(*Model).diagnosticsOpen() }

// Doctor is a panel, not a tab: five tabs, no sixth key, and D opens the panel on every tab and
// esc, q or D close it without moving the tab.
func TestDoctorIsAPanelOpenedByDOnEveryTab(t *testing.T) {
	en := entriesFor(fake("a", core.Ready), fake("b", core.Broken))
	var m0 tea.Model = sized(New(en, WithTheme(asciiTheme())), 100, 32)
	m0.(*Model).doctor.seq = 1
	m0, _ = m0.Update(doctorMsg{report: core.DoctorReport(t.Context(), "", en), seq: 1})
	if n := len(m0.(*Model).tabs); n != 6 {
		t.Fatalf("%d tabs, want 6 (Board, Tasks, Leases, Queues, Agents, Factory)", n)
	}
	if got := activeTab(press(m0, "7")); got != "Board" {
		t.Errorf("7 moved to %s: there is no seventh tab", got)
	}
	for i, tab := range []string{"Board", "Tasks", "Leases", "Queues", "Agents", "Factory"} {
		for _, closer := range []string{"esc", "q", "D"} {
			m := press(m0, string(rune('1'+i)))
			m = press(m, "D")
			if !doctorOpen(m) {
				t.Fatalf("%s: D did not open Doctor", tab)
			}
			out := strings.Join(lines(m), "\n")
			for _, want := range []string{"▸ Settings - Doctor", "Areas", "esc close"} {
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
	for _, lvl := range []core.HealthLevel{core.HealthOK, core.HealthPreparing, core.HealthAttention, core.HealthBlocked} {
		for _, w := range []int{40, 41, 59, 60, 61, 80, 99, 100, 120, 140, 200} {
			for _, k := range []string{"1", "2", "3", "4", "5", "6"} {
				m := press(sized(pm(t, 100, 32), w, 24), k)
				m, _ = m.Update(healthMsg{level: lvl, n: 3, seq: m.(*Model).healthSeq})
				h := head(m)
				if !strings.ContainsAny(h, "●!×…") {
					t.Errorf("%s %dx24 tab %s: no indicator in %q", lvl, w, k, h)
				}
				if lvl != core.HealthOK && lvl != core.HealthPreparing && !strings.Contains(h, "3") {
					t.Errorf("%s %dx24 tab %s: the count is missing in %q", lvl, w, k, h)
				}
			}
		}
	}
	m := press(pm(t, 100, 32), "1")
	m, _ = m.Update(healthMsg{level: core.HealthAttention, n: 3, seq: m.(*Model).healthSeq})
	if h := head(m); !strings.Contains(h, "! 3 need attention · D") {
		t.Errorf("at 100 columns the indicator says it in words: %q", h)
	}
	if h := head(sized(m, 70, 24)); !strings.Contains(h, "! 3 need attention") {
		t.Errorf("at 70x24 the words still fit: %q", h)
	}
	// first run: neutral wording, no count, and never "blocked"
	m, _ = m.Update(healthMsg{level: core.HealthPreparing, seq: m.(*Model).healthSeq})
	if h := head(sized(m, 100, 32)); !strings.Contains(h, "… preparing") || strings.Contains(h, "blocked") || strings.Contains(h, "need attention") {
		t.Errorf("preparing is neutral: %q", h)
	}
	// before onboarding: neutral wording, no count, never blocked or "need attention"
	m, _ = m.Update(healthMsg{level: core.HealthSetup, seq: m.(*Model).healthSeq})
	if h := head(sized(m, 100, 32)); !strings.Contains(h, "finish setup") || strings.Contains(h, "blocked") || strings.Contains(h, "need attention") {
		t.Errorf("setup is neutral: %q", h)
	}
	// without color the level is still told by glyph and words, not only by the dot's color
	m, _ = m.Update(healthMsg{level: core.HealthBlocked, n: 2, seq: m.(*Model).healthSeq})
	if h := head(sized(m, 100, 32)); !strings.Contains(h, "× 2 blocked") || strings.Contains(h, "need attention") {
		t.Errorf("a blocked level has its own glyph and word: %q", h)
	}
}

func TestHealthIndicatorIsAbsentUntilReadAndInADemo(t *testing.T) {
	m := sized(New(nil, WithTheme(asciiTheme())), 100, 32)
	if strings.ContainsAny(head(m), "●!×") {
		t.Errorf("an unread health is drawn: %q", head(m))
	}
	demo := lambe.NewDemo()
	d := New([]core.Entry{{Module: demo, Detection: demo.Detect(t.Context())}}, WithTheme(asciiTheme()))
	if d.healthCmd() != nil {
		t.Error("a demo session reads no health")
	}
}

// The header read is core's overview: a fake with no tracker is a first run, so "finish setup", not blocked.
func TestHealthReadComesFromTheCoreOverview(t *testing.T) {
	m := New(entriesFor(fake("a", core.Ready)), WithTheme(asciiTheme()))
	got, ok := m.healthCmd()().(healthMsg)
	if !ok || got.level != core.HealthSetup || got.n != 0 {
		t.Errorf("health %+v ok=%v", got, ok)
	}
	if got.seq != m.healthSeq {
		t.Error("the read carries its sequence")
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

// capturingSection stands in for a form or confirm screen: it owns every key.
type capturingSection struct{ *doctorSection }

func (capturingSection) Capturing() bool { return true }

func withHealth(t *testing.T, reads *[]core.HealthLevel) *Model {
	t.Helper()
	m := New(entriesFor(fake("a", core.Ready)), WithTheme(asciiTheme()))
	m.readHealth = func(context.Context, []core.Entry) (core.HealthLevel, int) {
		l := (*reads)[0]
		if len(*reads) > 1 {
			*reads = (*reads)[1:]
		}
		if l == core.HealthOK {
			return l, 0
		}
		return l, 2
	}
	return m
}

// An external fix shows up: the next tick reads again and the dot flips from attention to ok.
func TestTheHealthTickReadsAgainAndTheDotFlips(t *testing.T) {
	reads := []core.HealthLevel{core.HealthAttention, core.HealthOK}
	var m tea.Model = sized(withHealth(t, &reads), 100, 32)
	m = runCmd(m, m.(*Model).healthCmd())
	if h := head(m); !strings.Contains(h, "! 2 need attention") {
		t.Fatalf("first read: %q", h)
	}
	m, cmd := m.Update(healthTickMsg{})
	if cmd == nil {
		t.Fatal("the tick re-arms itself and reads")
	}
	m = run(t, m, cmd)
	if h := head(m); !strings.Contains(h, "● ok") {
		t.Errorf("after the fix: %q", h)
	}
}

// One read at a time, none while a plan or a form is on screen, and one follow-up when asked for mid-read.
func TestTheHealthReadNeverOverlapsAndWaitsOutAConfirm(t *testing.T) {
	reads := []core.HealthLevel{core.HealthOK}
	m := withHealth(t, &reads)
	first := m.healthCmd()
	if first == nil || m.healthCmd() != nil || !m.healthAgain {
		t.Fatal("a second read must not start while one is in flight, and must be remembered")
	}
	var tm tea.Model = m
	tm, cmd := tm.Update(first())
	if cmd == nil || m.healthAgain {
		t.Error("the remembered read follows the first")
	}
	m.healthBusy = false
	// a capturing section (a form, a filter or a confirm screen) holds the tick's read back
	m.tabs[m.sel].sec = capturingSection{newDoctorSection(nil)}
	tm, cmd = tm.Update(healthTickMsg{})
	if m.healthBusy {
		t.Error("a read started under an open form")
	}
	if cmd == nil {
		t.Error("the tick must re-arm even when it skips")
	}
}

// A read that a newer read or a Doctor report overtook is dropped.
func TestAStaleHealthReadIsDropped(t *testing.T) {
	reads := []core.HealthLevel{core.HealthOK}
	m := withHealth(t, &reads)
	old := m.healthCmd()
	m.healthBusy = false
	m.healthCmd() // a newer read
	staleMsg := old()
	m.Update(staleMsg)
	if m.health.level != "" {
		t.Errorf("a stale read was applied: %+v", m.health)
	}
	// a Doctor report outranks a header read still in flight
	reads = []core.HealthLevel{core.HealthAttention}
	m2 := withHealth(t, &reads)
	inflight := m2.healthCmd()
	m2.doctor.seq = 1
	m2.Update(doctorMsg{report: core.Report{Overview: &core.Overview{Ready: true}}, seq: 1})
	m2.Update(inflight())
	if m2.health.level != core.HealthOK {
		t.Errorf("an older header read overwrote the Doctor report: %+v", m2.health)
	}
}

// First run: Doctor leads with "Finish setup", never "Needs attention" or a failure count.
func TestDoctorBeforeOnboardingSaysFinishSetup(t *testing.T) {
	d := newDoctorSection(nil)
	d.SetTheme(asciiTheme())
	var m tea.Model = d
	ov := core.Overview{Onboarding: true, Headline: "Finish setup: no tracker yet", Attention: []string{"Tasks: no tracker yet"}}
	m, _ = m.Update(doctorMsg{report: core.Report{Overview: &ov}})
	v := sized(m, 120, 40).View()
	if !strings.Contains(v, "Finish setup") || strings.Contains(v, "Needs attention") || strings.Contains(v, "fail") {
		t.Errorf("first run must not read as a failure:\n%s", v)
	}
}

// Diagnostics is a pane of Settings: tab moves between the interface checklist and the checks, D opens it from
// the checklist, and a shows the built-in components.
func TestDiagnosticsIsAPaneOfSettings(t *testing.T) {
	m := press(pm(t, 120, 40), ",")
	if m.(*Model).settings == nil || m.(*Model).diagnosticsOpen() {
		t.Fatal(", opens Settings on the interface pane")
	}
	m = press(m, "D")
	if !m.(*Model).diagnosticsOpen() {
		t.Fatal("D inside Settings shows Diagnostics")
	}
	if out := strings.Join(lines(m), "\n"); !strings.Contains(out, "Settings - Doctor") {
		t.Fatalf("pane title:\n%s", out)
	}
	m = press(m, "a")
	if !m.(*Model).doctor.advanced {
		t.Fatal("a shows the built-in components")
	}
	m = press(m, "tab")
	if m.(*Model).diagnosticsOpen() || m.(*Model).settings == nil {
		t.Fatal("tab goes back to the interface pane without closing Settings")
	}
	m = press(m, "esc")
	if m.(*Model).settings != nil {
		t.Fatal("esc closes Settings")
	}
}

func TestTabDiagnosticsIsTheOldDoctorTab(t *testing.T) {
	for _, name := range []string{"doctor", "Diagnostics"} {
		m := New(nil, WithTheme(asciiTheme()), WithFullView(noFullView), WithTab(name))
		if !m.diagnosticsOpen() {
			t.Errorf("--tab %s should open Settings > Diagnostics", name)
		}
	}
}
