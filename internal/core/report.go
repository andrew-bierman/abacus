package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

// ModuleReport is one module's slice of a doctor, status or version report.
type ModuleReport struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Detection Detection `json:"detection"`
	Checks    []Check   `json:"checks,omitempty"`
	Status    *Status   `json:"status,omitempty"`
}

// SchemaVersion is the version of the report JSON that native clients decode. Bump it
// only for a breaking change to Report, ModuleReport, Detection, Check or Status.
const SchemaVersion = 1

// Report is the typed result every front-end renders.
type Report struct {
	SchemaVersion int            `json:"schema_version"`
	Version       string         `json:"version"`
	Modules       []ModuleReport `json:"modules"`
	// Domains is the fleet-domain view; additive, so schema_version stays 1. Set by `status`.
	Domains *DomainsReport `json:"domains,omitempty"`
	// Workspaces is the global view's projects and their totals, set by `status --all`. Additive.
	Workspaces *WorkspacesReport `json:"workspaces,omitempty"`
	// Overview leads `doctor`: ready or needs attention, each domain and tool in one line.
	// Additive, so schema_version stays 1.
	Overview *Overview `json:"overview,omitempty"`
	// Bundled is the self-contained check, set by `version`. Additive.
	Bundled *BundledSummary `json:"bundled,omitempty"`
	// Contract says what this build offers a client, set by `version`. Additive.
	Contract *Contract `json:"contract,omitempty"`
	// Demo is true when the report was made from invented fixtures (--demo, ABACUS_DEMO=1). Additive.
	Demo bool `json:"demo,omitempty"`
	// Verbose asks the text form for the built-in components too; the JSON form always has them.
	Verbose bool `json:"-"`
}

// Contract is what `version --json` tells a client, so it can feature-detect instead of guessing from
// the version string. Everything here is additive within schema_version 1.
type Contract struct {
	SchemaVersion int `json:"schema_version"`
	// ErrorCodes is the version of the closed error-code set (ErrorCodesVersion).
	ErrorCodes int `json:"error_codes"`
	// PlanDigest: every write's --dry-run --json carries plan_digest and every write takes --expect-digest.
	PlanDigest bool `json:"plan_digest"`
	// Serve: `abacus serve --stdio` exists in this build.
	Serve bool `json:"serve"`
	// Capabilities are the optional features present, sorted, for example "demo" and "tracker".
	Capabilities []string `json:"capabilities"`
}

// ErrorCodesVersion is bumped whenever a code is added to or removed from ErrorCodes.
const ErrorCodesVersion = 2

// ServeSupported is true once `abacus serve --stdio` ships.
const ServeSupported = true

// ContractCapabilities are the optional client-visible features of this build, sorted.
var ContractCapabilities = []string{"bulk", "demo", "history", "reopen", "schema", "serve", "tracker"}

// NewContract is the contract section of this build.
func NewContract() *Contract {
	return &Contract{SchemaVersion: SchemaVersion, ErrorCodes: ErrorCodesVersion, PlanDigest: true, Serve: ServeSupported,
		Capabilities: append([]string{}, ContractCapabilities...)}
}

func newReport(version string) Report {
	return Report{SchemaVersion: SchemaVersion, Version: version, Modules: []ModuleReport{}}
}

// Exit codes shared by every front-end.
const (
	ExitOK    = 0
	ExitFail  = 1
	ExitUsage = 2
)

// ExitCode is the one exit-code rule: 1 only when a check failed, which includes a
// broken tool (found but unable to run). Absent, incompatible, warn, skip and an
// unreadable state never fail the run.
func (r Report) ExitCode() int {
	for _, m := range r.Modules {
		for _, c := range m.Checks {
			if c.Status == StatusFail {
				return ExitFail
			}
		}
	}
	return ExitOK
}

func base(e Entry) ModuleReport {
	return ModuleReport{ID: e.Module.ID(), Name: e.Module.Name(), Detection: e.Detection}
}

// present drops absent tools: `version` reports them, doctor and status do not.
func present(entries []Entry) []Entry {
	var out []Entry
	for _, e := range entries {
		if e.Detection.State != Absent {
			out = append(out, e)
		}
	}
	return out
}

// VersionReport lists every module's detection, absent ones included.
func VersionReport(version string, entries []Entry) Report {
	r := newReport(version)
	for _, e := range entries {
		if q, ok := e.Module.(interface{ Quiet() bool }); ok && q.Quiet() {
			continue
		}
		r.Modules = append(r.Modules, base(e))
	}
	b := SummarizeBundled(r.Modules)
	r.Bundled = &b
	r.Contract = NewContract()
	return r
}

// DoctorReport runs health checks on every present module. A broken tool is a failing
// check; an incompatible tool is a warn.
func DoctorReport(ctx context.Context, version string, entries []Entry) Report {
	r := newReport(version)
	ClearEmbeddedFailures() // a Doctor run tries a failed built-in tool again
	dom := readDomainsLite(ctx, entries)
	ov := overviewFrom(entries, dom)
	r.Overview = &ov
	list := present(entries)
	mods := make([]ModuleReport, len(list))
	var wg sync.WaitGroup
	for i, e := range list { // independent tools: run their doctors side by side
		wg.Add(1)
		go func() {
			defer wg.Done()
			m := base(e)
			switch e.Detection.State {
			case Broken:
				m.Checks = []Check{{Name: "tool", Status: StatusFail, Detail: e.Detection.Detail}}
			case Preparing: // not a failure: the first start of a freshly unpacked tool is slow
				m.Checks = []Check{{Name: "tool", Status: StatusWarn, Detail: e.Detection.Detail}}
			case Incompatible:
				m.Checks = []Check{{Name: "compatibility", Status: StatusWarn, Detail: e.Detection.Detail}}
			default:
				if err := Recovered(func() {
					if dd, ok := e.Module.(domainDoctor); ok {
						m.Checks = normalized(dd.DoctorWith(ctx, dom))
					} else {
						m.Checks = normalized(e.Module.Doctor(ctx))
					}
				}); err != nil {
					m.Checks = []Check{{Name: "doctor", Status: StatusFail, Detail: "its health check could not run: " + err.Error()}}
				}
			}
			mods[i] = m
		}()
	}
	wg.Wait()
	if ov.Onboarding {
		softenForOnboarding(mods)
	}
	withCheckResults(&ov, mods) // r.Overview points at ov
	r.Modules = append(r.Modules, mods...)
	return r
}

// domainDoctor is a module whose doctor can reuse the domain reads Doctor already made.
type domainDoctor interface {
	DoctorWith(context.Context, DomainsReport) []Check
}

// StatusReport reads state from every ready module concurrently while preserving module order.
func StatusReport(ctx context.Context, version string, entries []Entry) Report {
	r := newReport(version)
	list := present(entries)
	mods := make([]ModuleReport, len(list))
	var wg sync.WaitGroup
	for i, e := range list {
		wg.Add(1)
		go func(idx int, entry Entry) {
			defer wg.Done()
			m := base(entry)
			if entry.Detection.State == Ready {
				st := entry.Module.Status(ctx)
				m.Status = &st
			}
			mods[idx] = m
		}(i, e)
	}
	wg.Wait()
	r.Modules = append(r.Modules, mods...)
	return r
}

// normalized guards every module's checks with the declared status set.
func normalized(checks []Check) []Check {
	for i := range checks {
		checks[i].Status = checks[i].Status.Normalize()
	}
	return checks
}

// ReadDoctor turns a tool's `doctor` run (output, exit code, runner error) into checks, so
// no tool's red report reads green: an unreadable report is a failure, text is sanitized,
// statuses are normalized, an empty report is a failure on a non-zero exit (else a warning),
// and a non-zero exit with no failing check adds one.
func ReadDoctor(tool string, out []byte, exit int, err error) []Check {
	name := tool + " doctor"
	var raw []Check
	if err != nil || json.Unmarshal(out, &raw) != nil {
		return []Check{{Name: name, Status: StatusFail, Detail: "no readable doctor report"}}
	}
	if len(raw) == 0 {
		if exit != 0 {
			return []Check{{Name: name, Status: StatusFail, Detail: fmt.Sprintf("exited %d with an empty report", exit)}}
		}
		return []Check{{Name: name, Status: StatusWarn, Detail: "doctor reported no checks"}}
	}
	failed := false
	for i := range raw {
		raw[i].Name, raw[i].Detail, raw[i].Fix = ProductLabel(tool, Sanitize(raw[i].Name)), HideBuiltInPaths(Sanitize(raw[i].Detail)), builtInFix(Sanitize(raw[i].Fix))
		raw[i].Status = raw[i].Status.Normalize()
		failed = failed || raw[i].Status == StatusFail
	}
	if exit != 0 && !failed {
		raw = append(raw, Check{Name: name, Status: StatusFail, Detail: fmt.Sprintf("exited %d without reporting a failed check", exit)})
	}
	return raw
}

// builtInFix rewrites a built-in tool's own advice to run one of its commands: the built-in tools
// are not on the user's PATH, so the step to take is abacus's own setup.
func builtInFix(fix string) string {
	fix = strings.ReplaceAll(fix, " (or pass -config FILE)", "")
	return builtInCommand(strings.ReplaceAll(fix, "`lambe init`", "abacus setup"))
}
