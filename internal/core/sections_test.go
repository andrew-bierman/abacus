package core

import (
	"strings"
	"testing"
)

func mod(id string, st State, checks ...Check) ModuleReport {
	return ModuleReport{ID: id, Name: id, Detection: Detection{State: st}, Checks: checks}
}

func TestSectionWord(t *testing.T) {
	ok, warn, fail, skip := Check{Name: "a", Status: StatusOK}, Check{Name: "b", Status: StatusWarn}, Check{Name: "c", Status: StatusFail, Detail: "boom"}, Check{Name: "d", Status: StatusSkip}
	for name, c := range map[string]struct {
		mods []ModuleReport
		want string
	}{
		"all ok has no word":                               {[]ModuleReport{mod("lambe", Ready, ok)}, ""},
		"warn has no word":                                 {[]ModuleReport{mod("lambe", Ready, ok, warn)}, ""},
		"skip has no word":                                 {[]ModuleReport{mod("lambe", Ready, skip)}, ""},
		"a fail needs attention":                           {[]ModuleReport{mod("lambe", Ready, ok, fail)}, "needs attention"},
		"fail beats not-ready":                             {[]ModuleReport{mod("lambe", Broken, fail)}, "needs attention"},
		"incompatible names it":                            {[]ModuleReport{mod("lambe", Incompatible, warn)}, "incompatible"},
		"a fail in the second of two modules of one title": {[]ModuleReport{mod("agents", Ready, ok), mod("abtop", Ready, fail)}, "needs attention"},
	} {
		secs := Sections(c.mods)
		if len(secs) != 1 || secs[0].Word() != c.want {
			t.Errorf("%s: %+v", name, secs)
		}
	}
}

func TestSectionsMergeModulesOfOneTitle(t *testing.T) {
	secs := Sections([]ModuleReport{
		mod("agents", Ready, Check{Name: "processes", Status: StatusOK}),
		mod("lambe", Ready),
		mod("abtop", Ready, Check{Name: "live session monitor", Status: StatusOK}),
	})
	if len(secs) != 2 || secs[0].Title != "Agents" || len(secs[0].Checks) != 2 || len(secs[0].Modules) != 2 || secs[1].Title != "Queues" {
		t.Fatalf("%+v", secs)
	}
}

func TestWithCheckResults(t *testing.T) {
	failing := []ModuleReport{mod("lambe", Ready, Check{Name: "harness", Status: StatusFail, Detail: "gone"})}
	warning := []ModuleReport{mod("lambe", Ready, Check{Name: "service", Status: StatusWarn, Detail: "w"})}
	skipped := []ModuleReport{mod("lambe", Ready, Check{Name: "rex", Status: StatusSkip})}
	for name, c := range map[string]struct {
		in         Overview
		mods       []ModuleReport
		ready      bool
		headPrefix string
	}{
		"ok stays ready":                   {Overview{Ready: true, Headline: "Ready"}, []ModuleReport{mod("lambe", Ready, Check{Status: StatusOK})}, true, "Ready"},
		"warn stays ready":                 {Overview{Ready: true, Headline: "Ready"}, warning, true, "Ready"},
		"skip stays ready":                 {Overview{Ready: true, Headline: "Ready"}, skipped, true, "Ready"},
		"fail is needs attention":          {Overview{Ready: true, Headline: "Ready — 1 optional thing to set up"}, failing, false, "Needs attention: Queues: harness"},
		"fail before onboarding is a skip": {Overview{Onboarding: true, Headline: "Finish setup: x"}, failing, false, "Finish setup"},
		"already needs attention is kept":  {Overview{Headline: "Needs attention: tool cannot run"}, failing, false, "Needs attention: tool cannot run"},
		"still preparing is kept":          {Overview{Headline: "Still preparing the built-in tools"}, failing, false, "Still preparing"},
	} {
		o := c.in
		withCheckResults(&o, c.mods)
		if o.Ready != c.ready || !strings.HasPrefix(o.Headline, c.headPrefix) {
			t.Errorf("%s: ready=%v headline=%q", name, o.Ready, o.Headline)
		}
	}
}

func TestServiceReloadOffered(t *testing.T) {
	m := func(fix string) []ModuleReport {
		return []ModuleReport{mod("lambe", Ready, Check{Name: "background service", Status: StatusWarn, Fix: fix})}
	}
	if !ServiceReloadOffered(m("`abacus tool lambe service install --force` from a shell where it works")) {
		t.Fatal("the PATH warning offers the reload")
	}
	if ServiceReloadOffered(m("check it with doctor --config X; otherwise `abacus tool lambe service install --force --config Y`")) || ServiceReloadOffered(m("")) {
		t.Fatal("a config choice, or no fix, offers nothing")
	}
}
