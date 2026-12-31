package core_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

func readyEntry(id string, src core.Source) core.Entry {
	return core.Entry{Module: &modtest.Fake{IDStr: id}, Detection: core.Detection{State: core.Ready, Version: "1.0.0", Source: src, Path: "/x/" + id}}
}

func absentEntry(id, detail string) core.Entry {
	return core.Entry{Module: &modtest.Fake{IDStr: id}, Detection: core.Detection{State: core.Absent, Detail: detail}}
}

func allTools(src core.Source) []core.Entry {
	var es []core.Entry
	for _, id := range core.KnownTools {
		e := readyEntry(id, src)
		if id == "bd" {
			e.Module = tasksMod{Fake: &modtest.Fake{IDStr: "bd"}, rep: core.TasksReport{Header: core.Header{Source: core.SourceLive}, Counts: core.TaskCounts{Total: 1}}}
		}
		es = append(es, e)
	}
	return es
}

func idx(id string) int {
	for i, k := range core.KnownTools {
		if k == id {
			return i
		}
	}
	return -1
}

func TestAddonSummaryCountsReadyCopies(t *testing.T) {
	sum := func(es []core.Entry) core.AddonSummary {
		var mods []core.ModuleReport
		for _, e := range es {
			mods = append(mods, core.ModuleReport{ID: e.Module.ID(), Detection: e.Detection})
		}
		return core.SummarizeAddons(mods)
	}
	if b := sum(allTools(core.SourceAddon)); b.Line != "Add-ons: 5 of 5 ready" || !b.Complete() || b.Verified != 5 {
		t.Fatalf("%+v", b)
	}
	es := allTools(core.SourceAddon)
	es[idx("lambe")] = readyEntry("lambe", core.SourceOverride)
	if b := sum(es); b.Line != "Add-ons: 4 of 5 ready; 1 using your own copy (lambe)" || !b.Complete() {
		t.Fatalf("%+v", b)
	}
	es[idx("beads-lease")] = absentEntry("beads-lease", "x")
	if b := sum(es); !b.Complete() || b.Line != "Add-ons: 3 of 5 ready; 1 using your own copy (lambe); 1 not installed yet (beads-lease)" {
		t.Fatalf("%+v", b)
	}
	// A configured-but-absent tool is unusable and blocks Complete.
	es[idx("beads-lease")] = core.Entry{Module: &modtest.Fake{IDStr: "beads-lease"}, Detection: core.Detection{State: core.Absent, Detail: "x", Configured: true}}
	if b := sum(es); b.Complete() || b.Line != "Add-ons: 3 of 5 ready; 1 using your own copy (lambe); 1 not installed (beads-lease)" {
		t.Fatalf("%+v", b)
	}
	if b := sum(allTools(core.SourceDemo)); b.Line != "Add-ons: demo data, nothing to check" || !b.Complete() {
		t.Fatalf("%+v", b)
	}
	// All absent, nobody configured: not demo data, and not unusable.
	var absent []core.Entry
	for _, id := range core.KnownTools {
		absent = append(absent, absentEntry(id, "x"))
	}
	if b := sum(absent); b.Line != "Add-ons: 0 of 5 ready; 5 not installed yet (bd, lambe, beads-lease, board, abtop)" || len(b.Unusable) != 0 || len(b.NotInstalled) != 5 {
		t.Fatalf("all-absent summary = %+v", b)
	}
}

func TestAbsentAddonSaysHowToAddIt(t *testing.T) {
	o := core.BuildOverview(context.Background(), allTools(core.SourceAddon))
	if !o.Ready {
		t.Fatalf("%+v", o)
	}
	es := allTools(core.SourceAddon)
	es[idx("lambe")] = core.Entry{Module: &modtest.Fake{IDStr: "lambe"}, Detection: core.Detection{State: core.Absent, Detail: "lambe was not found", Configured: true}}
	o = core.BuildOverview(context.Background(), es)
	if o.Ready || !strings.Contains(o.Headline, "abacus addon install lambe") {
		t.Fatalf("%q", o.Headline)
	}
	if o.Addons.Line != "Add-ons: 4 of 5 ready; 1 not installed (lambe)" {
		t.Fatalf("%q", o.Addons.Line)
	}
	// An absent tool nobody configured is not a problem at all.
	es[idx("lambe")] = absentEntry("lambe", "lambe was not found")
	o = core.BuildOverview(context.Background(), es)
	if !o.Ready {
		t.Fatalf("unconfigured absent lambe blocked Ready: %+v", o)
	}
	if len(o.Addons.Unusable) != 0 || len(o.Addons.NotInstalled) != 1 {
		t.Fatalf("addons = %+v", o.Addons)
	}
}

func TestTheBoardIsAnAddonButNeverARequirement(t *testing.T) {
	es := allTools(core.SourceAddon)
	es[idx("board")] = absentEntry("board", "board was not found")
	o := core.BuildOverview(context.Background(), es)
	if !o.Ready {
		t.Fatalf("an absent Board never blocks Ready: %+v", o)
	}
	for _, tl := range o.Tools {
		if tl.ID == "board" && (tl.Label() != "unavailable" || !tl.Optional || !tl.Addon) {
			t.Fatalf("%+v label %q", tl, tl.Label())
		}
	}
}

func TestVersionJSONCarriesTheAddonSummary(t *testing.T) {
	r := core.VersionReport("1.2.3", allTools(core.SourceAddon))
	b, _ := json.Marshal(r)
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	addons, _ := m["addons"].(map[string]any)
	if m["schema_version"] != float64(1) || addons["line"] != "Add-ons: 5 of 5 ready" || addons["verified"] != float64(5) {
		t.Fatalf("%v", m)
	}
}

func TestDomainProblemNamesTheNeedNotTheTool(t *testing.T) {
	t.Chdir(t.TempDir()) // no .beads workspace: the setup wording
	for _, c := range []struct {
		d       core.DomainID
		refused string
		want    string
	}{
		{core.DomainLeases, "", "Leases need a shared lease server."},
		{core.DomainTasks, "could not write", "Tasks need a tracker; run abacus setup. Could not be set up: could not write."},
		{core.DomainQueues, "", "Queues need a run daemon."},
		{core.DomainBoard, "", "Board needs a message board."},
		{core.DomainLeases, "could not write into /tools/x: permission denied", "Leases need a shared lease server. Could not be set up: could not write into /tools/x: permission denied."},
		{core.DomainBoard, "the board does not match", "Board needs a message board."},
	} {
		if got := core.DomainProblem(c.d, c.refused); got != c.want {
			t.Errorf("%s refused=%q: got %q, want %q", c.d, c.refused, got, c.want)
		}
	}
}
