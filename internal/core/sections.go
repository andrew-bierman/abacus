package core

import "strings"

// Section is one titled part of Diagnostics. Several modules can be one part of the product (the process scan and the
// live session monitor are both "Agents"), so every front end groups the report's modules by title; the JSON report
// keeps them apart.
type Section struct {
	Title   string
	Modules []ModuleReport
	Checks  []Check
}

// Sections groups modules by their product title, in the order each title first appears.
func Sections(mods []ModuleReport) []Section {
	var out []Section
	for _, m := range mods {
		title := ProductTitle(m.ID, m.Name)
		i := -1
		for j := range out {
			if out[j].Title == title {
				i = j
			}
		}
		if i < 0 {
			out = append(out, Section{Title: title})
			i = len(out) - 1
		}
		out[i].Modules = append(out[i].Modules, m)
		out[i].Checks = append(out[i].Checks, m.Checks...)
	}
	return out
}

// Word is the one status word of a section, shown only when something is not fine: a failed check makes it "needs
// attention"; otherwise a tool that is not ready names its state. A section whose checks are ok, warned or skipped
// has no word (the checks carry their own).
func (s Section) Word() string {
	for _, c := range s.Checks {
		if c.Status.Normalize() == StatusFail {
			return "needs attention"
		}
	}
	for _, m := range s.Modules {
		if st := m.Detection.State; st != Ready && st != "" {
			return string(st)
		}
	}
	return ""
}

// firstFailure is the first failed check of the report as "Section: check: detail", "" when none failed.
func firstFailure(mods []ModuleReport) string {
	for _, s := range Sections(mods) {
		for _, c := range s.Checks {
			if c.Status.Normalize() == StatusFail {
				return s.Title + ": " + strings.TrimSpace(ProductCheckName(c.Name)+": "+c.Detail)
			}
		}
	}
	return ""
}

// withCheckResults folds the checks into the overview: a failed check means Needs attention, never Ready, unless the
// report is the first-run "finish setup" one (those checks were already turned into skips). Warnings, skips and ok
// change nothing here.
func withCheckResults(o *Overview, mods []ModuleReport) {
	if o.Onboarding {
		return
	}
	f := firstFailure(mods)
	if f == "" {
		return
	}
	if !o.Ready { // already Needs attention (a broken tool says the same) or still preparing: that is the news
		return
	}
	o.Attention = append([]string{f}, o.Attention...)
	o.Ready, o.Headline = false, "Needs attention: "+f
}
