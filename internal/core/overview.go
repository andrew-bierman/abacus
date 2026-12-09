package core

import (
	"context"
	"fmt"
	"strings"
)

// ToolLine is one tool in the overview: where it came from and which version.
type ToolLine struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	State   State  `json:"state"`
	Where   string `json:"where"` // built-in, bundled, PATH, override, demo or missing
	Version string `json:"version,omitempty"`
	Path    string `json:"path,omitempty"`
	Detail  string `json:"detail,omitempty"`
	// Note is an informational line: a bundled copy that was refused (and what ran instead), or a
	// version that differs from the pinned one. It never blocks anything.
	Note string `json:"note,omitempty"`
	// Bundled is true for the tools abacus ships itself; Optional for a tool it does not ship and
	// does not need (the Vercel Board CLI): its absence is not a problem.
	Bundled  bool `json:"bundled_tool,omitempty"`
	Optional bool `json:"optional,omitempty"`
}

// Label is the one word shown for where a tool came from. A tool that was not located is never
// "missing" to the user: abacus's own copy is "unavailable" (and Note says what to do), and an
// optional tool is "optional". Where keeps the raw value for JSON consumers.
func (t ToolLine) Label() string {
	if t.State == Preparing {
		return "preparing"
	}
	if t.Where == "" && t.State == Ready {
		return "found"
	}
	if t.Where == string(SourceEmbedded) {
		return "built in"
	}
	if t.Where != "missing" && t.Where != "" {
		return t.Where
	}
	if t.Bundled {
		return "unavailable"
	}
	if t.Optional {
		return "optional"
	}
	return "not found"
}

// DomainLine is one domain in the overview, in one plain line.
type DomainLine struct {
	Domain DomainID   `json:"domain"`
	Title  string     `json:"title"`
	State  Connection `json:"state"`
	Line   string     `json:"line"`
	Guide  *Guide     `json:"guide,omitempty"`
}

// Overview is what Doctor leads with: ready or needs attention, in plain language, then each
// domain in one line and each tool with where it was found. Additive to the doctor report.
type Overview struct {
	Ready bool `json:"ready"`
	// Onboarding is true until first-run setup is done (Tasks has no tracker yet) while nothing is
	// broken: the headline is then "Finish setup", health is HealthSetup and not-set-up checks are
	// skips, never failures. Additive.
	Onboarding bool         `json:"onboarding,omitempty"`
	Headline   string       `json:"headline"`
	Attention  []string     `json:"attention,omitempty"`
	Domains    []DomainLine `json:"domain_lines"`
	Tools      []ToolLine   `json:"tools"`
	// Bundled is the self-contained check: how many of the tools abacus ships were found as its
	// own verified copies. Additive. Ready needs bd, lambe and beads-lease usable.
	Bundled BundledSummary `json:"bundled"`
	// Unreadable is "project: why" for each project the Tasks read found but could not read; the text form
	// lists them under `doctor --verbose` and otherwise counts them in the Tasks line. Additive.
	Unreadable []string `json:"unreadable,omitempty"`
	// NotSetUp is "project: why" for each project that is only not set up on this machine (no database): not an
	// attention item, listed apart under `doctor --verbose`. Additive.
	NotSetUp []string `json:"not_set_up,omitempty"`
}

// HealthLevel is how a front-end colors the health indicator: ok (green), attention (amber: Ready,
// with optional things left to set up), blocked (red: something required is missing or broken) or
// preparing (neutral: first start still in progress).
type HealthLevel string

const (
	HealthOK        HealthLevel = "ok"
	HealthAttention HealthLevel = "attention"
	HealthBlocked   HealthLevel = "blocked"
	// HealthPreparing is first run: a built-in tool is still starting. It is neither a problem nor a
	// success, so a front-end shows it neutral and without a count.
	HealthPreparing HealthLevel = "preparing"
	// HealthSetup is before onboarding is done: nothing is broken, setup has not been finished. A
	// front-end shows it neutral ("Finish setup") and without a failure count.
	HealthSetup HealthLevel = "setup"
)

// Health is the one-glance summary of the overview: its level and how many things need attention.
func (o Overview) Health() (HealthLevel, int) {
	n := len(o.Attention)
	for _, t := range o.Tools {
		if t.State == Preparing && !o.Ready { // core's headline waits for it too; nothing here needs fixing
			return HealthPreparing, 0
		}
	}
	switch {
	case o.Onboarding:
		return HealthSetup, 0
	case !o.Ready:
		return HealthBlocked, max(n, 1)
	case n > 0:
		return HealthAttention, n
	}
	return HealthOK, 0
}

// BuildOverview reads each domain (without graph insights, which Doctor does not need) and
// summarizes it. Ready means Tasks works, no tool is broken, and abacus's own bd, lambe and
// beads-lease are usable; the other domains are optional and only add
// attention items.
func BuildOverview(ctx context.Context, entries []Entry) Overview {
	return overviewFrom(entries, readDomainsLite(ctx, entries))
}

// readDomainsLite reads every domain except the graph insights.
func readDomainsLite(ctx context.Context, entries []Entry) DomainsReport {
	var d DomainsReport
	d.readIndependent(WithLightReads(ctx), entries, nil)
	return d
}

func overviewFrom(entries []Entry, d DomainsReport) Overview {
	o := Overview{Ready: true, Unreadable: d.Tasks.Unreadable, NotSetUp: d.Tasks.NotSetUp}
	pinned := PinnedVersions()
	var required []string
	broken := false
	var shown []ModuleReport
	var unusable, optionalGone, preparing []string
	for _, e := range entries {
		if q, ok := e.Module.(interface{ Quiet() bool }); ok && q.Quiet() {
			continue
		}
		t := ToolLine{ID: e.Module.ID(), Name: e.Module.Name(), State: e.Detection.State, Where: string(e.Detection.Source),
			Version: e.Detection.Version, Path: e.Detection.Path, Detail: e.Detection.Detail, Bundled: IsBundledTool(e.Module.ID())}
		_, t.Optional = optionalAdds[t.ID]
		if e.Detection.State == Absent {
			t.Where = "missing"
		}
		t.Note = toolNote(e, t.Where, pinned)
		shown = append(shown, base(e))
		if e.Detection.State == Preparing {
			preparing = append(preparing, t.ID)
		}
		if e.Detection.State == Broken {
			broken = true
			required = append(required, t.Name+" cannot run: "+e.Detection.Detail)
		}
		switch {
		case t.Bundled && e.Detection.State == Incompatible: // usable by nobody: Ready needs a reason to wait
			required = append(required, t.ID+" cannot be used: "+e.Detection.Detail)
		case t.Bundled && e.Detection.State == Absent:
			unusable = append(unusable, t.ID)
			if t.Optional {
				optionalGone = append(optionalGone, AbsentSentence(t.ID, e.Detection.Detail))
			} else {
				required = append(required, AbsentSentence(t.ID, e.Detection.Detail))
			}
		}
		o.Tools = append(o.Tools, t)
	}
	o.Bundled = SummarizeBundled(shown)
	// First run: no tracker yet and no tool fault (every fault so far is in required or broken).
	onboarding := len(required) == 0 && !broken && len(preparing) == 0 &&
		(d.Tasks.Header.State == NeedsSetup || d.Tasks.Header.State == NotConnected)

	var setupItem string
	lines := []DomainLine{
		domainLine(d.Tasks.Header, func() string {
			if d.Tasks.Counts.Total == 0 {
				return "no tasks yet — add one from the Tasks tab (n)"
			}
			return d.Tasks.Summary
		}),
		domainLine(d.Leases.Header, func() string {
			if len(d.Leases.Leases) == 0 {
				return "no leases held right now"
			}
			return d.Leases.Summary
		}),
		domainLine(d.Queues.Header, func() string {
			if len(d.Queues.Runs) == 0 && len(d.Queues.Queue) == 0 {
				return "no runs or queued work yet"
			}
			return d.Queues.Summary
		}),
		domainLine(d.Board.Header, func() string { return d.Board.Summary }),
		domainLine(d.Agents.Header, func() string { return d.Agents.Summary }),
	}
	for i := range lines {
		l := lines[i]
		o.Domains = append(o.Domains, l)
		if l.State == Connected {
			continue
		}
		if tool, ok := bundledOwner(l.Domain); ok && l.State == NotConnected && contains(unusable, tool) {
			continue // the bundled-tool line above already says what is wrong and how to fix it
		}
		item := l.Title + ": " + l.Line
		if l.Domain == DomainTasks && onboarding {
			setupItem = item
			o.Attention = append(o.Attention, item)
			continue
		}
		if l.Domain == DomainTasks {
			required = append(required, item)
			continue
		}
		if optionalDomain(l.Domain) && (l.State == NotConnected || l.State == NeedsSetup) {
			continue // not set up is information on the domain's own line, not something to fix
		}
		o.Attention = append(o.Attention, item)
	}
	o.Attention = append(append(required, optionalGone...), o.Attention...)
	switch {
	case onboarding: // nothing is wrong: setup is not finished
		o.Ready, o.Onboarding = false, true
		o.Headline = "Finish setup: " + setupItem
	case len(preparing) > 0: // a tool still starting is a reason to wait, not a problem to fix
		o.Ready = false
		o.Headline = "Still preparing the built-in tools (first run only): " + strings.Join(preparing, ", ")
	case len(required) > 0 || broken:
		o.Ready = false
		o.Headline = "Needs attention: " + required[0]
	case len(o.Attention) > 0:
		o.Headline = "Ready"
		if n := len(o.Attention); n == 1 {
			o.Headline += " — 1 optional thing to set up"
		} else {
			o.Headline += fmt.Sprintf(" — %d optional things to set up", n)
		}
	default:
		o.Headline = "Ready"
	}
	return o
}

// optionalDomain is a domain abacus works without: leaving it unset is never a problem.
func optionalDomain(d DomainID) bool {
	return d == DomainLeases || d == DomainQueues || d == DomainBoard
}

func domainLine(h Header, connected func() string) DomainLine {
	l := DomainLine{Domain: h.Domain, Title: h.Title, State: h.State}
	switch h.State {
	case Connected:
		l.Line = connected()
	case NeedsSetup:
		l.Line, l.Guide = h.Setup.CLILine(), h.Setup
	case NotConnected, Degraded:
		// One line: the reason. The tab itself carries how to fix it.
		l.Line = strings.TrimSpace(h.Reason)
		if l.Line == "" {
			l.Line = h.HowToConnect
		}
	}
	if l.Line == "" {
		l.Line = string(h.State)
	}
	return l
}

func trimV(v string) string { return strings.TrimPrefix(strings.TrimSpace(v), "v") }

// toolNote explains, in plain words, a tool that is not abacus's own built-in copy: a built-in
// tool that is unavailable (and the one fix), one the user chose with an ABACUS_*_BIN override,
// and, only informationally, a version that differs from the one built in.
func toolNote(e Entry, where string, pinned map[string]string) string {
	d, id := e.Detection, e.Module.ID()
	var parts []string
	if where == "missing" {
		if s := AbsentSentence(id, d.Detail); s != d.Detail {
			parts = append(parts, s)
		}
	} else if IsBundledTool(id) {
		if n := bundledNote(id, d); n != "" {
			parts = append(parts, n)
		}
	}
	if p := pinned[id]; where == string(SourceEmbedded) && p != "" && d.Version != "" && trimV(d.Version) != trimV(p) {
		parts = append(parts, fmt.Sprintf("version %s differs from the built-in %s (informational)", trimV(d.Version), trimV(p)))
	}
	if p := pinned[id]; p != "" && d.State == Ready && where != string(SourceEmbedded) && where != string(SourceDemo) && where != "missing" {
		if n := UntestedNote(d.Version, p); n != "" {
			parts = append(parts, n)
		}
	}
	return strings.Join(parts, "; ")
}

func bundledOwner(d DomainID) (string, bool) {
	for tool, dom := range bundledDomain {
		if dom == d {
			return tool, true
		}
	}
	return "", false
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// PinnedVersions is tool -> the version built into this binary (empty in a development build).
// It is only ever used for an informational note.
func PinnedVersions() map[string]string { return EmbeddedVersions() }
