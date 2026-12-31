package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

func bundledEntries(lambe core.Detection) []core.Entry {
	var es []core.Entry
	for _, id := range core.KnownTools {
		det := core.Detection{State: core.Ready, Version: "1.0.0", Source: core.SourceAddon}
		if id == "lambe" {
			det = lambe
		}
		es = append(es, core.Entry{Module: &modtest.Fake{IDStr: id}, Detection: det})
	}
	return es
}

func doctorView(t *testing.T, es []core.Entry, w int) string {
	t.Helper()
	ov := core.BuildOverview(context.Background(), es)
	d := newDoctorSection(nil)
	d.SetTheme(asciiTheme())
	var m tea.Model = d
	m, _ = m.Update(doctorMsg{report: core.Report{Overview: &ov}})
	return sized(m, w, 60).View()
}

func TestDoctorLeadsWithWhatFailedAndTheOneFixNotAMissingTool(t *testing.T) {
	v := doctorView(t, bundledEntries(core.Detection{State: core.Absent, Detail: "lambe is not available (bundled copy ignored: could not write into /x: permission denied)", Configured: true}), 260)
	for _, want := range []string{"Needs attention", "Add-ons: 4 of 5 ready; 1 not installed (lambe)", "(unavailable)", "abacus addon install lambe"} {
		if !strings.Contains(v, want) {
			t.Errorf("missing %q:\n%s", want, v)
		}
	}
	for _, bad := range []string{"missing", "dev-bundle"} {
		if strings.Contains(v, bad) {
			t.Errorf("a user is never told %q:\n%s", bad, v)
		}
	}
}

func TestDoctorKeepsTheBuiltInLineQuietWhenAllAreReady(t *testing.T) {
	v := doctorView(t, bundledEntries(core.Detection{State: core.Ready, Version: "1.0.0", Source: core.SourceAddon}), 100)
	if strings.Contains(v, "Built-in tools") || strings.Contains(v, "unavailable") {
		t.Errorf("%s", v)
	}
}
