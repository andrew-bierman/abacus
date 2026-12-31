package core

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

// Add-ons are opt-in: abacus works without any of them, and each one is added with
// `abacus addon install <name>` (pinned and sha256-verified) or by putting the tool on PATH.
// This file owns the words for a tool that is not installed yet, or could not be used.

// IsAddonTool reports whether id is one of the add-on tools.
func IsAddonTool(id string) bool {
	for _, k := range KnownTools {
		if k == id {
			return true
		}
	}
	return false
}

// AddonInstallCommand is the one command that adds a tool, or "" when there is no
// pinned add-on for it. `abacus addon install board` is still a valid command, but
// it only prints the npm command: board has no upstream release binary to download.
func AddonInstallCommand(tool string) string {
	if _, ok := LookupAddonPin(tool); ok {
		return "abacus addon install " + tool
	}
	return ""
}

// AddonFix is the one fix for a tool that could not be used: install it, or point at it.
// An npm-kind pin (board) has no release binary, so its fix is the pinned npm command,
// not a download that does not exist.
func AddonFix(tool, why string) string {
	if pin, ok := LookupAddonPin(tool); ok && pin.Kind == "npm" {
		return "Put " + tool + " on PATH, or run `npm install -g " + pin.Package + "@" + pin.Version + "`."
	}
	if cmd := AddonInstallCommand(tool); cmd != "" {
		return "Run `" + cmd + "` (or put " + tool + " on PATH)."
	}
	return "Put " + tool + " on PATH, or set ABACUS_" + strings.ToUpper(strings.ReplaceAll(tool, "-", "_")) + "_BIN."
}

// AddonProblem is the sentence for a tool that was not located, or could not be used.
func AddonProblem(tool, why string) string {
	if why == "" {
		return tool + " is not installed. " + AddonFix(tool, "")
	}
	return tool + " could not be used: " + strings.TrimSuffix(Sanitize(why), ".") + ". " + AddonFix(tool, why)
}

// AddonSummary is the add-on line for Doctor and status: how many are ready, which are
// using a copy the user supplied, and which are not installed yet.
type AddonSummary struct {
	Total        int      `json:"total"`
	Verified     int      `json:"verified"`
	Elsewhere    []string `json:"elsewhere,omitempty"`
	Unusable     []string `json:"unusable,omitempty"`
	NotInstalled []string `json:"not_installed,omitempty"`
	Preparing    []string `json:"preparing,omitempty"`
	Line         string   `json:"line"`
}

func (s AddonSummary) Complete() bool {
	return s.Total > 0 && len(s.Unusable) == 0 && len(s.Preparing) == 0
}

// SummarizeAddons counts detections by source. A tool found on PATH or by override is
// "elsewhere": usable, but not an installed add-on.
func SummarizeAddons(mods []ModuleReport) AddonSummary {
	s := AddonSummary{}
	nonDemoReady := 0
	for _, m := range mods {
		if !IsAddonTool(m.ID) {
			continue
		}
		s.Total++
		switch {
		case m.Detection.State == Ready && m.Detection.Source == SourceAddon:
			s.Verified++
		case m.Detection.State == Ready && (m.Detection.Source == SourcePATH || m.Detection.Source == SourceOverride || m.Detection.Source == SourceBundled):
			s.Elsewhere = append(s.Elsewhere, m.ID)
		case m.Detection.State == Ready:
			// demo data (SourceDemo or unset): nothing to check
		case m.Detection.State == Preparing:
			s.Preparing = append(s.Preparing, m.ID)
		case m.Detection.State == Absent && m.Detection.Configured:
			// Configured but not there: a real problem, counted as unusable.
			s.Unusable = append(s.Unusable, m.ID)
		case m.Detection.State == Absent:
			// Nobody configured this tool: not installed, but not unusable.
			s.NotInstalled = append(s.NotInstalled, m.ID)
		case m.Detection.State != Ready:
			s.Unusable = append(s.Unusable, m.ID)
		}
		if m.Detection.State == Ready && m.Detection.Source != SourceDemo && m.Detection.Source != "" {
			nonDemoReady++
		}
	}
	if s.Total > 0 && len(s.Unusable) == 0 && len(s.Preparing) == 0 && nonDemoReady == 0 && len(s.NotInstalled) == 0 && len(s.Elsewhere) == 0 && s.Verified == 0 {
		s.Line = "Add-ons: demo data, nothing to check"
		return s
	}
	s.Line = addonLine(s)
	return s
}

func addonLine(s AddonSummary) string {
	if s.Total == 0 {
		return "Add-ons: none"
	}
	parts := []string{fmt.Sprintf("Add-ons: %d of %d ready", s.Verified, s.Total)}
	if len(s.Elsewhere) > 0 {
		parts = append(parts, fmt.Sprintf("%d using your own copy (%s)", len(s.Elsewhere), strings.Join(s.Elsewhere, ", ")))
	}
	if len(s.Unusable) > 0 {
		parts = append(parts, fmt.Sprintf("%d not installed (%s)", len(s.Unusable), strings.Join(s.Unusable, ", ")))
	}
	if len(s.NotInstalled) > 0 {
		parts = append(parts, fmt.Sprintf("%d not installed yet (%s)", len(s.NotInstalled), strings.Join(s.NotInstalled, ", ")))
	}
	if len(s.Preparing) > 0 {
		parts = append(parts, fmt.Sprintf("%d preparing (%s)", len(s.Preparing), strings.Join(s.Preparing, ", ")))
	}
	return strings.Join(parts, "; ")
}

// AddonExecProblem says, in plain words, why an installed add-on could not even be started:
// the folder does not allow running programs (a noexec mount), or the system blocked it
// (macOS quarantine or Gatekeeper), or the system killed it with a signal right away.
// "" when path is not an installed add-on or the failure is something else.
func AddonExecProblem(path string, exit int, err error) string {
	if InstalledAddon(filepath.Base(path)) != path {
		return ""
	}
	if errors.Is(err, ErrTimedOut) || errors.Is(err, ErrCanceled) || errors.Is(err, ErrOutputTooLarge) {
		return ""
	}
	var why string
	switch {
	case err != nil:
		low := strings.ToLower(err.Error())
		if !(errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.ENOEXEC) ||
			strings.Contains(low, "permission denied") || strings.Contains(low, "not permitted") || strings.Contains(low, "exec format")) {
			return ""
		}
		why = "the folder does not allow running programs (a noexec mount), or the system blocked it"
	case exit == -1:
		why = "the system stopped it right away"
	default:
		return ""
	}
	return fmt.Sprintf("%s could not be started (%s). Run `abacus addon install %s` again, or put %s on PATH.", filepath.Base(path), why, filepath.Base(path), filepath.Base(path))
}

// addonDomain is the domain each add-on tool carries; a tool that backs no domain keeps its tool sentence.
var addonDomain = map[DomainID]string{
	DomainTasks:  "bd",
	DomainLeases: "beads-lease",
	DomainQueues: "lambe",
	DomainBoard:  "board",
}

func toolOfDomain(d DomainID) (string, bool) {
	tool, ok := addonDomain[d]
	return tool, ok
}

func domainOfTool(tool string) (DomainID, bool) {
	for d, t := range addonDomain {
		if t == tool {
			return d, true
		}
	}
	return "", false
}

var domainNeeds = map[DomainID]string{
	DomainTasks:  "Tasks need a tracker; run abacus setup.",
	DomainLeases: "Leases need a shared lease server.",
	DomainQueues: "Queues need a run daemon.",
	DomainBoard:  "Board needs a message board.",
}

// unsafeRefused matches refusal text that would name a tool, the PATH advice or an install step;
// such text is left out of a tab.
var unsafeRefused = regexp.MustCompile(`(?i)\b(bd|lambe|beads-lease|bv|abtop|board)\b|\bPATH\b|install|dev-bundle|make bundle|npm i|npx|scripts/|re-extract`)

// domainNeed is the sentence for a domain with no usable provider. Tasks
// with a .beads workspace already in place only lack the bd tool, so the
// fix is installing it, not running setup (which would create a workspace).
func domainNeed(d DomainID) string {
	if d == DomainTasks && HasTracker("") {
		return "Tasks need a tracker; run `abacus addon install bd`."
	}
	return domainNeeds[d]
}

// DomainProblem is the sentence a domain shows when it has no usable provider. Domain
// words only: the tool and its install command belong to Doctor and the CLI, never a tab.
func DomainProblem(d DomainID, refused string) string {
	s := domainNeed(d)
	if refused == "" || unsafeRefused.MatchString(refused) {
		return s
	}
	return s + " Could not be set up: " + strings.TrimSuffix(Sanitize(refused), ".") + "."
}

// AbsentSentence is what to show for a tool that was not located.
func AbsentSentence(tool, detail string) string {
	if IsAddonTool(tool) {
		return AddonProblem(tool, "")
	}
	if s, ok := optionalAdds[tool]; ok {
		return s
	}
	return detail
}

// HowToConnectFor is the "how to connect" line for a domain with no provider: the domain
// need, plus the one install command when the domain's tool has a pin. Tab bodies use
// DomainProblem instead, which names no tool.
func HowToConnectFor(d DomainID, refused ...string) string {
	r := ""
	if len(refused) > 0 {
		r = refused[0]
	}
	s := DomainProblem(d, r)
	if tool, ok := toolOfDomain(d); ok {
		if cmd := AddonInstallCommand(tool); cmd != "" && !strings.Contains(s, cmd) {
			s += " Add it with `" + cmd + "`."
		}
	}
	return s
}

// HowToConnectInsights is the insights line when the tracker tool is absent: domain words only.
func HowToConnectInsights() string {
	if HasTracker("") {
		return "Graph insights need a tracker; run `abacus addon install bd`."
	}
	return "Graph insights need a tracker; run abacus setup."
}

// optionalAdds names what a tool that nothing else needs adds, by module ID.
var optionalAdds = map[string]string{
	"abtop": "optional: adds richer live detail to the Agents tab (context use, rate limits, ports, subagents); everything else works without it",
	"board": "optional: adds the Board tab (channels, threads and tasks); everything else works without it",
}

// OptionalAdds returns the optional-adds note for a tool, or "".
func OptionalAdds(tool string) string { return optionalAdds[tool] }

// CheckInstalled is used by service_reload; see addon_store.go.

// refusedMarker separates a refusal from the detail that carries it.
const refusedMarker = "(copy ignored: "

// refusedReason extracts the refusal after the marker, or "".
func RefusedReason(detail string) string {
	if i := strings.Index(detail, refusedMarker); i >= 0 {
		return strings.TrimSuffix(detail[i+len(refusedMarker):], ")")
	}
	return ""
}

// addonWhat is the tool sentence for a tool that backs no domain.
func addonWhat(tool, refused string) string {
	if refused == "" {
		return AddonProblem(tool, "")
	}
	return AddonProblem(tool, refused)
}

// howToConnectFor is the how-to-connect line for a domain: domain words only.
func howToConnectFor(d DomainID, reason string) string {
	return DomainProblem(d, reason)
}

// HowToConnectInsightsUI is the insights how-to-connect line.
func HowToConnectInsightsUI() string { return HowToConnectInsights() }

// addonNote is the note for a ready add-on tool whose version differs from the pin.
func addonNote(id string, d Detection) string {
	if p, ok := LookupAddonPin(id); ok && d.Version != "" && trimV(d.Version) != trimV(p.Version) {
		return fmt.Sprintf("version %s differs from the pinned %s (informational)", trimV(d.Version), trimV(p.Version))
	}
	return ""
}

// NeedsLook reports whether the summary needs a human look: anything not ready, or a tool
// using a copy the user supplied.
func (s AddonSummary) NeedsLook() bool { return !s.Complete() || len(s.Elsewhere) > 0 }
