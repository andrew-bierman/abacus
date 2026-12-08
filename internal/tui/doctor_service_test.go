package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/andrew-bierman/abacus/internal/core"
)

func serviceDoctor() *doctorSection {
	d := newDoctorSection(nil)
	d.SetTheme(asciiTheme())
	d.loaded = true
	d.report = core.Report{Modules: []core.ModuleReport{{ID: "lambe", Name: "Lambe", Detection: core.Detection{State: core.Ready},
		Checks: []core.Check{{Name: "background service", Status: core.StatusWarn, Detail: "d", Fix: "`abacus tool lambe service install --force`"}}}}}
	return d
}

func keyS(r string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(r)} }

func TestServiceReloadAsksFirstAndOnlyYConfirms(t *testing.T) {
	d := serviceDoctor()
	if cmd := d.key(keyS("S")); cmd != nil || !d.confirmSvc || !d.Capturing() {
		t.Fatal("S must only ask")
	}
	if v := strings.Join(strings.Fields(ansi.Strip(strings.Join(d.lines(80), " "))), " "); !strings.Contains(v, "Reinstalls the Queues background service") || !strings.Contains(v, "Press y to confirm") {
		t.Fatalf("the question says what it does:\n%s", v)
	}
	if cmd := d.key(keyS("x")); cmd != nil || d.confirmSvc {
		t.Fatal("any other key cancels and runs nothing")
	}
	d.key(keyS("S"))
	if cmd := d.key(keyS("y")); cmd == nil {
		t.Fatal("y runs the reload")
	}
}

func TestServiceReloadIsOnlyOfferedWhenTheCheckAsksForIt(t *testing.T) {
	d := serviceDoctor()
	d.report.Modules[0].Checks[0].Fix = ""
	if d.key(keyS("S")); d.confirmSvc {
		t.Fatal("no service warning, no offer")
	}
}
