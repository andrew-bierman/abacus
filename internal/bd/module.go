// Package bd is the Tasks provider and writer. It composes the Beads CLI only through
// `bd ... --json`: reads always run `--readonly`, writes only through the separate write
// allowlist in guard.go, and only after core's confirm step.
package bd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/brand"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/taskview"
	"github.com/andrew-bierman/abacus/internal/trackerstore"
)

// Options configure the module; every process boundary is injectable.
type Options struct {
	Bin      string // explicit binary; empty means look it up on PATH
	Dir      string // tracker directory passed as -C; empty means the working directory
	LookPath func(string) (string, error)
	Runner   core.Runner
	Timeout  time.Duration
	// ExportRunner runs the one large read (export). Nil means the Runner when one was injected,
	// else a real process with stdout capped at ExportMaxOut and a longer deadline.
	ExportRunner core.Runner

	// Ref, when set, replaces Dir with a directory shared with other modules (the graph engine), so a
	// workspace created while abacus runs is read without a restart.
	Ref *core.TrackerRef
	// InitDir is the managed workspace a confirmed `bd init` may create. Set only when there
	// is no tracker to read; it is the one directory the init write can touch.
	InitDir string
	// ConfigMissing is the tracker_dir saved in the config when that path no longer holds a
	// tracker. Tasks then says so plainly and nothing offers to replace it.
	ConfigMissing string
	// SingleTracker makes Snapshot require one tracker without scanning for projects.
	SingleTracker bool
	// Where returns the folders to scan and the extra single trackers (the recent list): what the
	// all-workspaces view reads. With no tracker selected and at least one found, Tasks is ready in
	// that view and nothing asks for a choice. Nil means nothing is scanned.
	Where func() (roots, extra []string)
	// Rules is the user's exclude and include setting for the all-workspaces scan.
	Rules core.ScanRules
	// Store keeps each found tracker's last read for the all-trackers view; nil keeps nothing.
	Store core.SnapshotStore
	// OnInit persists the new workspace (the config file); it runs after a successful init.
	OnInit func(dir string) error
	// InitRunner runs `bd init` with dir as its working directory (bd init refuses -C for a
	// directory with no tracker yet). Nil means a real process with a longer deadline.
	InitRunner func(dir string) core.Runner
}

// Module is the Beads CLI as a core module, Tasks provider and task writer.
type Module struct {
	core.Locator
	o Options

	// dirMu guards o.Dir and o.InitDir, the two options a confirmed init rewrites while other goroutines
	// read them. It is not mu: Found holds mu across a scan of the disk, which a read of a path must not wait for.
	dirMu sync.RWMutex
	// exportWait is Export's own deadline (exportTimeout; shorter only in tests).
	exportWait time.Duration

	mu             sync.Mutex
	found          core.ProjectDiscovery
	foundAt        time.Time
	counts         map[string]countMemo  // by project directory: see cachedCounts
	countsInflight map[string]*countCall // by dir + fingerprint key: coalesces concurrent status reads
}

type countCall struct {
	done   chan struct{}
	counts core.TaskCounts
	err    error
	cut    bool
}

// discoveryTTL is how long a scan for the guide is kept (Guide runs on every read).
const discoveryTTL = 30 * time.Second

// Found is what a scan of the roots finds: the trackers Tasks shows together when none is selected.
func (m *Module) Found() core.ProjectDiscovery {
	if m.o.Where == nil {
		return core.ProjectDiscovery{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.foundAt.IsZero() || time.Since(m.foundAt) > discoveryTTL {
		roots, extra := m.o.Where()
		m.found, m.foundAt = m.o.Rules.Apply(core.DiscoverProjectsCached(m.o.Store, roots, append(extra, m.o.Rules.IncludedDirs()...))), time.Now()
	}
	return m.found
}

// ExportMaxOut is the most export stdout that is kept (one byte over the graph engine's 64 MiB
// limit, so "too large" is detectable); a bd that prints more is stopped there.
const ExportMaxOut = 64<<20 + 1

// exportTimeout is longer than a normal read: the export walks every issue.
const exportTimeout = 30 * time.Second

// New returns the tracker module configured by o.
func New(o Options) *Module {
	if o.ExportRunner == nil {
		if o.Runner == nil {
			o.ExportRunner = core.ExecRunner{Scrub: core.ScrubBeadsEnv, MaxOut: ExportMaxOut, StopAtMax: true, Timeout: exportTimeout}
		} else {
			o.ExportRunner = o.Runner
		}
	}
	if o.Runner == nil {
		o.Runner = core.ExecRunner{Scrub: core.ScrubBeadsEnv}
	}
	if o.LookPath == nil {
		o.LookPath = exec.LookPath
	}
	if o.Timeout <= 0 {
		o.Timeout = core.DefaultExecTimeout
	}
	return &Module{o: o, exportWait: exportTimeout}
}

// ownDeadline turns a runner's "canceled" into a timeout when what ended the command was the deadline this
// module put on it (own), not the caller (parent): ExecRunner sees only that the context it was handed is
// done, so the module's deadline would otherwise read as a cancel. A caller that canceled, or whose own
// deadline passed, stays canceled.
//
// It serves reads only, so a command that never started because the caller's time was up is a cancel too: the
// runner's "not applied" is about writes.
func ownDeadline(parent, own context.Context, d time.Duration, err error) error {
	if errors.Is(err, core.ErrNotStarted) && parent.Err() != nil {
		return fmt.Errorf("%w: %w", core.ErrCanceled, parent.Err())
	}
	if err == nil || errors.Is(err, core.ErrTimedOut) || !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if parent.Err() != nil || !errors.Is(own.Err(), context.DeadlineExceeded) {
		return err
	}
	return fmt.Errorf("%w after %s", core.ErrTimedOut, d)
}

func (m *Module) ID() string   { return "bd" }
func (m *Module) Name() string { return "bd" }

// TrackerDir is the directory Tasks reads ("" means the working directory).
func (m *Module) TrackerDir() string {
	if m.o.Ref != nil {
		return m.o.Ref.Dir()
	}
	m.dirMu.RLock()
	defer m.dirMu.RUnlock()
	return m.o.Dir
}

// InitDir is where a confirmed init would create the workspace ("" when none is offered).
func (m *Module) InitDir() string {
	m.dirMu.RLock()
	defer m.dirMu.RUnlock()
	return m.o.InitDir
}

// Domain and Guide make bd the Tasks guider: with no tracker to read it offers the workspace.
func (m *Module) Domain() core.DomainID { return core.DomainTasks }

// writeBlocked refuses a write when the installed bd exists but was rejected as unsafe and a PATH
// bd was used for reading instead: a write never silently falls back to a different binary.
func (m *Module) writeBlocked() error {
	if f := m.Located(); f.Src == core.SourcePATH && f.Ignored != "" {
		return fmt.Errorf("not writing: %s; not writing with a different copy of bd", f.Ignored)
	}
	return nil
}

func (m *Module) configMissing() *core.NotConnectedError {
	if m.o.ConfigMissing == "" || m.TrackerDir() != "" || core.HasTracker("") {
		return nil
	}
	if root := core.SavedTrackerDir(m.o.ConfigMissing); root != m.o.ConfigMissing { // saved by an earlier version, which looked upwards
		return &core.NotConnectedError{
			Reason:       "The folder saved in your settings (" + m.o.ConfigMissing + ") is inside a tracker, not a tracker itself.",
			HowToConnect: "To use the tracker it is in, run: " + brand.Name + " config set tracker_dir " + core.DisplayArgv([]string{root})}
	}
	return &core.NotConnectedError{
		Reason:       "The tracker saved in your settings (" + m.o.ConfigMissing + ") is not there any more.",
		HowToConnect: "Restore it, or clear the setting with: " + brand.Name + ` config set tracker_dir ""  (abacus will then offer a new workspace).`}
}

func (m *Module) Guide(context.Context) *core.Guide {
	if m.TrackerDir() != "" || core.HasTracker("") || m.o.ConfigMissing != "" {
		return nil
	}
	initDir := m.InitDir() // read once: a confirmed init clears it from another goroutine
	if initDir == "" {
		if len(m.Found().Projects) > 0 {
			return nil // global: every tracker found is shown together; a project is only a filter
		}
		// abacus finds the trackers in your projects; it does not make one.
		return &core.Guide{Domain: core.DomainTasks, Step: core.StepWorkspace, Message: "No project found yet", Action: "set the folder that holds your projects",
			Detail: "abacus looked for trackers in your repositories and found none. It does not create one. Run it inside a project, pass --tracker DIR, or set the folder that holds your projects: " + brand.Name + " config set roots ~/Code"}
	}
	if h, _ := core.InspectWorkspace(initDir); h == core.WorkspaceHalfBuilt {
		return &core.Guide{Domain: core.DomainTasks, Step: core.StepRepair, Message: "Your fleet workspace was only partly created", Action: "repair it (nothing is deleted)",
			Detail: "The unfinished files in " + initDir + " will be moved aside, not deleted, and the workspace created again."}
	}
	return &core.Guide{Domain: core.DomainTasks, Step: core.StepWorkspace, Message: "No workspace yet", Action: "create a workspace",
		Detail: "Only for tasks that belong to no repository. It will be created in " + initDir + " and abacus will use it from then on."}
}

// supportedSchema is the only `bd version --json` schema_version this module reads.
const supportedSchema = 1

// dirArgs is a aimed at the tracker at dir. An operation takes TrackerDir once and hands it down: the session can
// be switched to another tracker while bd runs, and what bd answered belongs to the one it was run on.
func dirArgs(dir string, a ...string) []string {
	if dir != "" {
		return append([]string{"-C", dir}, a...)
	}
	return a
}

// errNoTracker is what a read says when no tracker is selected. bd is not run then: even a read
// makes bd create state of its own where it finds none.
const noTrackerText = "no project tracker found: run abacus inside a project, pass --tracker DIR, or set roots (`" + brand.Name + " config set roots ~/Code`)"

var errNoTracker = errors.New(noTrackerText)

// errNoTrackerWrite is the same refusal as a typed not-connected error, so a writer (the local
// applier and the serve protocol) reports a missing tracker rather than a generic failure.
func errNoTrackerWrite() error { return &core.NotConnectedError{Reason: noTrackerText} }

// noTracker reports that nothing names a tracker: no directory was chosen and the working
// directory is not inside one.
func (m *Module) noTracker() bool { return noTrackerAt(m.TrackerDir()) }

func noTrackerAt(dir string) bool { return dir == "" && !core.HasTracker("") }

// read runs one allowlisted read.
func (m *Module) read(ctx context.Context, a []string) ([]byte, int, error) {
	out, _, exit, err := m.readSplit(ctx, m.TrackerDir(), a)
	return out, exit, err
}

// readSplit is read of the tracker at dir, with bd's stderr, where it says why it failed.
func (m *Module) readSplit(ctx context.Context, dir string, a []string) (out, errOut []byte, exit int, err error) {
	if noTrackerAt(dir) {
		return nil, nil, -1, errNoTracker
	}
	args := dirArgs(dir, a...)
	if !readAllowed(args, dir) {
		return nil, nil, -1, fmt.Errorf("bd %q is not allowed: reads are fixed", args)
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(parent, m.o.Timeout)
	defer cancel()
	if sr, ok := m.o.Runner.(core.SplitRunner); ok {
		out, errOut, exit, err = sr.RunSplit(ctx, m.Bin(), args...)
	} else {
		out, exit, err = m.o.Runner.Run(ctx, m.Bin(), args...)
	}
	return out, errOut, exit, ownDeadline(parent, ctx, m.o.Timeout, err)
}

// readFailed says why the read named what (as in "bd list") failed, in bd's own words when it gave any.
func readFailed(what string, out, errOut []byte, exit int, err error) error {
	switch {
	case errors.Is(err, core.ErrTimedOut):
		return fmt.Errorf("%s timed out", what)
	case err != nil:
		return fmt.Errorf("%s could not run: %s", what, core.Sanitize(err.Error()))
	}
	switch why, line := bdSays(errOut, out); {
	case why != "":
		return fmt.Errorf("%s exited %d%s", what, exit, stderrTail([]byte(why)))
	case line != "":
		return fmt.Errorf("%s exited %d: %s", what, exit, line)
	}
	return fmt.Errorf("%s exited %d", what, exit)
}

// bdSays is why bd failed, from its output streams in the order given: the error of a JSON answer, else the first
// plain line. bd prints its own warnings (the permissions of .beads, on every run in a cloned repository) before the
// reason, so they are skipped, and stand in only when there is nothing else.
func bdSays(streams ...[]byte) (jsonErr, line string) {
	for _, b := range streams {
		b = skipWarnings(b)
		if _, why := decodeIssue(b); why != "" { // with --json bd may answer {"error": "..."}
			return why, ""
		}
		if l := firstLine(b); l != "" {
			return "", l
		}
	}
	for _, b := range streams {
		if l := firstLine(b); l != "" {
			return "", l
		}
	}
	return "", ""
}

// skipWarnings is b without the blank lines, warnings and "beads:" notices it starts with. The indented lines under a
// warning belong to it: bd explains one on several ("warning: beads.role not configured", then how to set it).
func skipWarnings(b []byte) []byte {
	inWarning := false
	for len(b) > 0 {
		l, rest, _ := bytes.Cut(b, []byte("\n"))
		t := bytes.ToLower(bytes.TrimSpace(l))
		switch {
		case len(t) == 0:
		case bytes.HasPrefix(t, []byte("warning:")), bytes.HasPrefix(t, []byte("beads: ")):
			inWarning = true
		case inWarning && (l[0] == ' ' || l[0] == '\t'):
		default:
			return b
		}
		b = rest
	}
	return b
}

// landedDespiteError reports a failed write whose change is already in the tracker: bd commits the change first and
// its version commit after it, and exits 1 when only the second failed.
func landedDespiteError(streams ...[]byte) bool {
	for _, b := range streams {
		s := strings.ToLower(string(b))
		if strings.Contains(s, "failed to commit:") || strings.Contains(s, "write commit result indeterminate") {
			return true
		}
	}
	return false
}

func (m *Module) Detect(ctx context.Context) core.Detection {
	// The default files store needs no bd binary: a .tasks dir in the
	// working directory is a ready tracker on its own.
	dir := m.TrackerDir()
	if dir == "" {
		if cwd, err := os.Getwd(); err == nil {
			dir = cwd
		}
	}
	if dir != "" && trackerstore.AdapterOf(dir) == "files" && trackerstore.HasLocalStore(dir) {
		return core.Detection{State: core.Ready, Detail: "files store"}
	}
	if _, absent := m.Find("bd", m.o.Bin, m.o.LookPath); absent != "" {
		return core.Detection{State: core.Absent, Detail: absent, Configured: m.o.Bin != ""}
	}
	// version needs no tracker, so it never takes -C: a bad tracker dir must not read as a broken install.
	cctx, cancel := context.WithTimeout(ctx, core.ExecTimeout(ctx, m.o.Timeout)) // the retry of a slow detection is given longer
	defer cancel()
	out, exit, err := m.o.Runner.Run(cctx, m.Bin(), readVersion...)
	if p := core.AddonExecProblem(m.Bin(), exit, err); p != "" {
		return core.Detection{State: core.Broken, Detail: p}
	}
	if err != nil {
		return core.Detection{State: core.Broken, Detail: "bd version could not run: " + core.Sanitize(err.Error())}
	}
	if exit != 0 {
		return core.Detection{State: core.Broken, Detail: fmt.Sprintf("bd version exited %d", exit)}
	}
	var v struct {
		Version       string `json:"version"`
		SchemaVersion int    `json:"schema_version"`
	}
	if json.Unmarshal(out, &v) != nil || v.Version == "" {
		return core.Detection{State: core.Incompatible, Detail: "bd version --json: unreadable output"}
	}
	ver := core.Sanitize(v.Version)
	if v.SchemaVersion != supportedSchema {
		return core.Detection{State: core.Incompatible, Version: ver, APIVersion: v.SchemaVersion,
			Detail: fmt.Sprintf("schema_version %d unsupported (supported: %d)", v.SchemaVersion, supportedSchema)}
	}
	return core.Detection{State: core.Ready, Version: ver, APIVersion: v.SchemaVersion}
}

const noTrackerHint = "no tracker found here: run abacus inside a tracker directory or set ABACUS_BD_DIR"

type statusDoc struct {
	SchemaVersion int `json:"schema_version"`
	Summary       struct {
		Total      int `json:"total_issues"`
		Open       int `json:"open_issues"`
		InProgress int `json:"in_progress_issues"`
		Blocked    int `json:"blocked_issues"`
		Closed     int `json:"closed_issues"`
		Deferred   int `json:"deferred_issues"`
		Ready      int `json:"ready_issues"`
	} `json:"summary"`
}

type issueJSON struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Status    string   `json:"status"`
	Priority  int      `json:"priority"`
	Type      string   `json:"issue_type"`
	Assignee  string   `json:"assignee"`
	UpdatedAt string   `json:"updated_at"`
	Labels    []string `json:"labels"`
	// Dependencies are what this issue depends on (its blockers, with the kind of each link).
	Dependencies []struct {
		ID   string `json:"id"`
		Type string `json:"dependency_type"`
	} `json:"dependencies"`
}

func (m *Module) Doctor(ctx context.Context) []core.Check {
	r, err := m.Tasks(ctx)
	if err == nil && r.Reason != "" { // the tracker is here and was read in part: there is nothing to point elsewhere
		return []core.Check{{Name: "tracker", Status: core.StatusWarn, Detail: core.Sanitize(r.Reason)}}
	}
	if err != nil {
		// An install that runs but has no tracker here is not broken: a warning with a fix.
		return []core.Check{{Name: "tracker", Status: core.StatusWarn, Detail: core.Sanitize(err.Error()), Fix: "run abacus in a tracker directory or set ABACUS_BD_DIR"}}
	}
	return []core.Check{{Name: "tracker", Status: core.StatusOK, Detail: "tracker readable"}}
}

// DoctorWith is Doctor over an already-read Tasks header, so the overview and the doctor do not
// each read the tracker.
func (m *Module) DoctorWith(_ context.Context, d core.DomainsReport) []core.Check {
	h := d.Tasks.Header
	switch h.State {
	case core.Connected:
		return []core.Check{{Name: "tracker", Status: core.StatusOK, Detail: "tracker readable"}}
	case core.NeedsSetup:
		return []core.Check{{Name: "tracker", Status: core.StatusWarn, Detail: core.Sanitize(h.Setup.Message), Fix: "run " + brand.Name + " setup, or press the setup key on the Tasks tab"}}
	}
	fix := h.HowToConnect
	if fix == "" && h.Summary == "" { // a summary means the counts were read: the tracker is here
		fix = "run abacus in a tracker directory or set ABACUS_BD_DIR"
	}
	return []core.Check{{Name: "tracker", Status: core.StatusWarn, Detail: core.Sanitize(h.Reason), Fix: core.Sanitize(fix)}}
}

func (m *Module) Status(ctx context.Context) core.Status {
	r, err := m.Tasks(ctx)
	if err != nil {
		return core.Status{Unavailable: core.Sanitize(err.Error())}
	}
	return core.Status{Summary: r.Summarize()}
}

// Tasks is the compact Tasks read: counts plus the most recently changed issues. It is
// deliberately not an issue browser.
func (m *Module) Tasks(ctx context.Context) (core.TasksReport, error) {
	if nc := m.configMissing(); nc != nil {
		return core.TasksReport{}, nc
	}
	if g := m.Guide(ctx); g != nil {
		return core.TasksReport{}, &core.NeedsSetupError{Guide: *g}
	}
	dir := m.TrackerDir()
	if noTrackerAt(dir) {
		return m.allTasks(ctx)
	}
	if ctx.Err() != nil {
		if _, err := m.statusCounts(ctx, dir); err != nil {
			return core.TasksReport{}, err
		}
	}
	listCtx, cancelList := context.WithCancel(ctx)
	var (
		out, errOut []byte
		exit        int
		listErr     error
		wg          sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		out, errOut, exit, listErr = m.readSplit(listCtx, dir, readList)
	}()
	counts, err := m.statusCounts(ctx, dir)
	if err != nil {
		cancelList()
		wg.Wait()
		return core.TasksReport{}, err
	}
	wg.Wait()
	cancelList()
	r := core.TasksReport{Header: core.Header{Source: core.SourceLive}, Counts: counts}
	// The counts are already read: a list that fails costs the recent tasks and says why, not the whole answer.
	var issues []issueJSON
	switch {
	case listErr != nil || exit != 0:
		r.Reason = "the recent tasks could not be read: " + readFailed("bd list", out, errOut, exit, listErr).Error()
	case json.Unmarshal(out, &issues) != nil:
		r.Reason, issues = "the recent tasks could not be read: bd list: unreadable output", nil
	}
	for _, i := range issues {
		r.Recent = append(r.Recent, core.Task{ID: core.Sanitize(i.ID), Title: core.Sanitize(i.Title), Status: core.Sanitize(i.Status),
			Priority: i.Priority, Type: core.Sanitize(i.Type), Assignee: core.Sanitize(i.Assignee), UpdatedAt: core.Sanitize(i.UpdatedAt)})
	}
	return r, nil
}

// statusCounts is the count the tracker at dir keeps of its tasks (`bd status`): one cheap call, no export.
func (m *Module) statusCounts(ctx context.Context, dir string) (core.TaskCounts, error) {
	out, errOut, exit, err := m.readSplit(ctx, dir, readStatus)
	switch {
	case errors.Is(err, core.ErrTimedOut):
		return core.TaskCounts{}, errors.New("bd timed out reading the tracker")
	case err != nil:
		return core.TaskCounts{}, fmt.Errorf("bd could not run: %s", core.Sanitize(err.Error()))
	case exit != 0 && core.TrackerRoot(dir) == "":
		return core.TaskCounts{}, errors.New(noTrackerHint)
	case exit != 0: // the tracker is there: bd says what is wrong with it
		return core.TaskCounts{}, readFailed("bd status", out, errOut, exit, nil)
	}
	var st statusDoc
	if json.Unmarshal(out, &st) != nil {
		return core.TaskCounts{}, errors.New("bd status: unreadable output")
	}
	if st.SchemaVersion != supportedSchema {
		return core.TaskCounts{}, fmt.Errorf("bd status: unsupported schema_version %d", st.SchemaVersion)
	}
	s := st.Summary
	return core.TaskCounts{Total: s.Total, Open: s.Open, InProgress: s.InProgress, Blocked: s.Blocked, Deferred: s.Deferred, Closed: s.Closed, Ready: s.Ready}, nil
}

// allSnapshot is every tracker found, merged: what Tasks shows when none is selected. Read only.
func (m *Module) allSnapshot(ctx context.Context) (core.TaskSnapshot, error) {
	snap, _ := m.allRead(ctx)
	return snap, nil
}

// allRead is allSnapshot with the per-project outcomes it was merged from.
func (m *Module) allRead(ctx context.Context) (core.TaskSnapshot, []core.ProjectRead) {
	reads := core.ReadProjectsCached(ctx, m.Found().Projects, m.SourceFor, m.o.Store, nil)
	snap := core.MergeProjects(reads)
	if snap.ReadAt.IsZero() {
		snap.ReadAt = time.Now()
	}
	return snap, reads
}

// countMemo is one tracker's counts and the fingerprint they were read under.
type countMemo struct {
	key    string
	counts core.TaskCounts
	at     time.Time
}

// countsTTL bounds how long unchanged counts are trusted, so that a bd which stopped working still shows.
const countsTTL = 10 * time.Minute

// cachedCounts is tracker's statusCounts, reused while the tracker at dir has not changed: a front-end that
// refreshes asks for them again and again, and each ask is one bd process per tracker. A tracker with no
// fingerprint (server mode) is asked every time.
func (m *Module) cachedCounts(ctx context.Context, dir string, tracker *Module) (core.TaskCounts, error) {
	fp, err := tracker.Fingerprint(ctx)
	if err != nil || fp == "" {
		return tracker.statusCounts(ctx, dir)
	}
	key := fp + "|" + core.FolderFingerprint(dir)
	inflightKey := dir + "\x00" + key
	for {
		m.mu.Lock()
		if kept, ok := m.counts[dir]; ok && kept.key == key && time.Since(kept.at) < countsTTL {
			m.mu.Unlock()
			return kept.counts, nil
		}
		if call := m.countsInflight[inflightKey]; call != nil {
			m.mu.Unlock()
			select {
			case <-call.done:
				if !call.cut {
					return call.counts, call.err
				}
				continue
			case <-ctx.Done():
				return core.TaskCounts{}, ctx.Err()
			}
		}
		call := &countCall{done: make(chan struct{}), cut: true}
		if m.countsInflight == nil {
			m.countsInflight = map[string]*countCall{}
		}
		m.countsInflight[inflightKey] = call
		m.mu.Unlock()

		var c core.TaskCounts
		var runErr error
		func() {
			defer func() {
				m.mu.Lock()
				if runErr == nil {
					if m.counts == nil {
						m.counts = map[string]countMemo{}
					}
					m.counts[dir] = countMemo{key, c, time.Now()}
				}
				delete(m.countsInflight, inflightKey)
				m.mu.Unlock()
				call.counts, call.err = c, runErr
				call.cut = runErr != nil && ctx.Err() != nil
				close(call.done)
			}()
			c, runErr = tracker.statusCounts(ctx, dir)
		}()
		return c, runErr
	}
}

// allCounts is allTasks for a caller that only needs counts (doctor): each tracker's own `bd status`, no export,
// no task parsed. A tracker that cannot be read is listed in Unreadable, never one failure each.
func (m *Module) allCounts(ctx context.Context) (core.TasksReport, error) {
	found := m.Found()
	reads := core.ReadCountsCached(ctx, found.Projects, func(c context.Context, p core.Project) (core.TaskCounts, error) {
		if _, err := core.ValidateTrackerDir(p.Dir); err != nil {
			return core.TaskCounts{}, err
		}
		return m.cachedCounts(c, p.Dir, m.SourceFor(p).(projectSource).m)
	}, m.o.Store)
	var r core.TasksReport
	r.Source, r.TotalOnly = core.SourceLive, true
	for _, x := range reads {
		if x.Err == nil {
			r.Counts.Total += x.Counts.Total // bd's own open/blocked/ready differ from abacus's derived ones: only the total is shown
		}
	}
	r.Unreadable, r.NotSetUp = core.UnreadableOutcomes(len(reads), func(i int) (core.Project, error) { return reads[i].Project, reads[i].Err })
	return r, nil
}

func (m *Module) allTasks(ctx context.Context) (core.TasksReport, error) {
	if core.LightReads(ctx) {
		return m.allCounts(ctx)
	}
	snap, reads := m.allRead(ctx)
	v := taskview.Build(snap, time.Now())
	r := core.TasksReport{Header: core.Header{Source: core.SourceLive, Summary: fmt.Sprintf("%d projects found, showing all", len(m.Found().Projects))}, Counts: v.Counts(), Unreadable: core.Unreadable(reads), NotSetUp: core.NotSetUp(reads)}
	for _, row := range v.List(taskview.ListOptions{Sort: taskview.Sort{Key: taskview.SortUpdated, Desc: true}}).Rows {
		if len(r.Recent) == 8 {
			break
		}
		r.Recent = append(r.Recent, core.Task{ID: core.Sanitize(row.ID), Title: core.Sanitize(row.Title), Status: core.Sanitize(string(row.Status)),
			Priority: row.Priority, Type: core.Sanitize(row.Type), Assignee: core.Sanitize(row.Assignee), UpdatedAt: row.UpdatedAt})
	}
	return r, nil
}

// Snapshot reads the whole tracker once (`bd --readonly export`) for the Tasks list and detail.
// Every view derives from this one read, so they cannot disagree about what is blocked or ready.
func (m *Module) Snapshot(ctx context.Context) (core.TaskSnapshot, error) {
	// Non-bd trackers (files default, tk, protocol v1 command) read through
	// taskstore; bd-dolt keeps the export path, which carries bulk comments,
	// design/notes/acceptance that taskstore List drops (taskstore#16).
	// The files default counts only when this dir actually holds a store
	// (.tasks) or an adapter is configured: a bare subfolder of a bd
	// project still reads through bd, which walks up to find .beads.
	dir := m.TrackerDir()
	if dir == "" {
		if cwd, err := os.Getwd(); err == nil {
			dir = cwd
		}
	}
	if dir != "" && trackerstore.AdapterOf(dir) != "bd-dolt" && trackerstore.HasLocalStore(dir) {
		tasks, err := trackerstore.ListAll(ctx, dir)
		if err != nil {
			return core.TaskSnapshot{}, err
		}
		snap := trackerstore.ToSnapshot(tasks, time.Now(), filepath.Base(dir))
		snap.Root, _ = filepath.Abs(dir)
		return snap, nil
	}
	if nc := m.configMissing(); nc != nil {
		return core.TaskSnapshot{}, nc
	}
	if m.o.SingleTracker && m.noTracker() {
		return core.TaskSnapshot{}, &core.NotConnectedError{
			Reason: "Export requires a tracker.", HowToConnect: "Run inside a tracker or pass --tracker DIR.",
		}
	}
	if g := m.Guide(ctx); g != nil {
		return core.TaskSnapshot{}, &core.NeedsSetupError{Guide: *g}
	}
	dir = m.TrackerDir()
	if noTrackerAt(dir) {
		return m.allSnapshot(ctx)
	}
	export := func(ctx context.Context) (core.TaskSnapshot, error) { return m.snapshotOf(ctx, dir) }
	// Reads of one tracker at one fingerprint hold the same data, so concurrent ones share one export. With no
	// fingerprint a write between two reads cannot be seen, so each runs its own.
	fp, err := fingerprintOf(ctx, dir)
	if err != nil || fp == "" {
		return export(ctx)
	}
	return exports.do(ctx, m.Bin()+"\x00"+dir+"\x00"+fp, export)
}

// snapshotOf is Snapshot's one read of the tracker at dir.
func (m *Module) snapshotOf(ctx context.Context, dir string) (core.TaskSnapshot, error) {
	out, err := m.exportOf(ctx, dir) // capped, with the long export deadline
	switch {
	case errors.Is(err, core.ErrOutputTooLarge):
		return core.TaskSnapshot{}, taskview.ErrTooLarge
	case err != nil:
		return core.TaskSnapshot{}, err
	}
	// Name the directory that holds the tracker, as bd finds it from the configured or working
	// directory, so the header says which project the list and a write really use.
	name, root := "", core.TrackerRoot(dir)
	if root != "" {
		name = filepath.Base(root)
	} else if dir != "" {
		name = filepath.Base(dir)
		root, _ = filepath.Abs(dir)
	}
	snap, err := taskview.Parse(bytes.NewReader(out), time.Now(), name)
	snap.Root = root // the absolute project directory: what per-project state is keyed on
	return snap, err
}

// InitPreflight is whether an init could run now: the same two checks RunTask makes first, with
// no side effects, so a repair never moves files when init could not follow.
func (m *Module) InitPreflight() error {
	if err := m.writeBlocked(); err != nil {
		return err
	}
	if m.Bin() == "" {
		if _, absent := m.Find("bd", m.o.Bin, m.o.LookPath); absent != "" {
			return errors.New(absent)
		}
	}
	return nil
}

// RunTask runs a planned write. It re-checks the write allowlist, so nothing but a built
// argv can reach the process, and decodes bd's `--json` answer (an object or a one-element array).
func (m *Module) RunTask(ctx context.Context, argv []string) (core.TaskResult, error) {
	dir := m.TrackerDir() // once: a switch while bd runs must not check its answer against another tracker
	if len(argv) < 2 || argv[0] != "bd" || !writeAllowed(argv[1:], dir) {
		return core.TaskResult{}, errors.New("refused: not an allowed bd write")
	}
	if err := m.writeBlocked(); err != nil {
		return core.TaskResult{}, err
	}
	if argv[1] != "init" && noTrackerAt(dir) {
		return core.TaskResult{}, errNoTrackerWrite()
	}
	if m.Bin() == "" {
		if _, absent := m.Find("bd", m.o.Bin, m.o.LookPath); absent != "" {
			return core.TaskResult{}, errors.New(absent)
		}
	}
	if argv[1] == "init" {
		if m.InitDir() == "" { // no workspace is offered (or it was already created): an init argv has nowhere to run
			return core.TaskResult{}, errors.New("refused: bd init is only allowed in the managed workspace, and none is offered")
		}
		return m.runInit(ctx, argv[1:])
	}
	verb, _ := stripDir(argv[1:], dir) // the write itself, after any -C
	ctx, cancel := context.WithTimeout(ctx, m.o.Timeout)
	defer cancel()
	// stderr is kept apart: bd explains plain-text refusals ("cannot close blocked issue", "already open")
	// there, while stdout carries the JSON answer.
	var out, errOut []byte
	var exit int
	var err error
	if sr, ok := m.o.Runner.(core.SplitRunner); ok {
		out, errOut, exit, err = sr.RunSplit(ctx, m.Bin(), argv[1:]...)
	} else {
		out, exit, err = m.o.Runner.Run(ctx, m.Bin(), argv[1:]...)
	}
	if err != nil {
		if errors.Is(err, core.ErrNotStarted) { // bd never ran: definitely not applied, and worded so
			return core.TaskResult{}, err
		}
		if errors.Is(err, core.ErrTimedOut) || errors.Is(err, core.ErrCanceled) {
			return core.TaskResult{}, unknownOutcomeFor(argv[1:], dir)
		}
		if errors.Is(err, exec.ErrWaitDelay) { // bd exited 0, so it may have written; only its answer is lost
			return core.TaskResult{}, core.UnknownOutcome("bd finished but its answer could not be read; check the task before retrying")
		}
		return core.TaskResult{}, fmt.Errorf("bd write could not run: %s", core.Sanitize(err.Error()))
	}
	if exit < 0 { // killed by a signal: it may have written first
		return core.TaskResult{}, unknownOutcomeFor(argv[1:], dir)
	}
	// bd's own exit code for a precondition (--if-status) that no longer held: only an update carries one.
	if exit == 13 && verb[0] == "update" {
		return core.TaskResult{}, core.ErrChanged
	}
	issue, bdErr := decodeIssue(out)
	if exit != 0 {
		if landedDespiteError(out, errOut) {
			if verb[0] == "comment" { // not idempotent: a retry could post it twice
				return core.TaskResult{}, core.UnknownOutcome("bd could not finish saving; the comment may have been added: check the task's comments before retrying")
			}
			return core.TaskResult{}, core.UnknownOutcome("bd could not finish saving, but the change may already be there: check the task before retrying")
		}
		if answered(verb, out) {
			return core.TaskResult{}, savedThenFailed(verb, exit, out, errOut)
		}
		if bdErr != "" {
			return core.TaskResult{}, errors.New("bd: " + core.Sanitize(bdErr))
		}
		switch why, line := bdSays(errOut, out); {
		case why != "":
			return core.TaskResult{}, errors.New("bd: " + core.Sanitize(why))
		case line != "":
			return core.TaskResult{}, fmt.Errorf("bd exited %d: %s", exit, line)
		}
		return core.TaskResult{}, fmt.Errorf("bd exited %d", exit)
	}
	if bdErr != "" {
		return core.TaskResult{}, errors.New("bd: " + core.Sanitize(bdErr))
	}
	// A dependency and a comment answer with their own object, not an issue.
	if verb[0] == "dep" || verb[0] == "comment" {
		return edgeOrCommentResult(verb, out)
	}
	// Exit 0 is not enough: the write counts only if bd returned the issue that was asked for.
	if issue.ID == "" {
		if verb[0] == "reopen" { // bd exits 0 without an answer when there was nothing to reopen
			switch said := strings.ToLower(string(out) + string(errOut)); {
			case strings.Contains(said, "already open"):
				return core.TaskResult{}, errors.New("already open: nothing to do")
			case strings.Contains(said, "is not closed (status: "):
				return core.TaskResult{}, errors.New("not closed: nothing to reopen")
			}
		}
		return core.TaskResult{}, core.UnknownOutcome("bd wrote but returned no issue: check the tracker; refresh before retrying")
	}
	if want := requestedID(argv[1:], dir); want != "" && issue.ID != want {
		return core.TaskResult{}, core.UnknownOutcome(fmt.Sprintf("bd returned an unexpected issue (%s, wanted %s): check the tracker; refresh before retrying", core.Sanitize(issue.ID), want))
	}
	// A status change counts only when the answer carries the status that was asked for, and a re-read
	// of the task agrees (a read that cannot be made does not undo a write bd itself confirmed).
	if want := wantedStatus(argv[1:], dir); want != "" {
		if issue.Status != want {
			return core.TaskResult{}, core.AppliedMismatch(fmt.Sprintf("written, but bd answered with status %s, not %s: changed by someone else? check the tracker", core.Sanitize(issue.Status), want))
		}
		if t, err := m.readTask(ctx, dir, issue.ID); err == nil && t.Status != want {
			return core.TaskResult{}, core.AppliedMismatch(fmt.Sprintf("written, but the status is now %s, not %s: changed by someone else?", core.Sanitize(t.Status), want))
		}
	}
	if err := checkEdit(argv[1:], dir, issue); err != nil {
		return core.TaskResult{}, err
	}
	return core.TaskResult{ID: core.Sanitize(issue.ID), Title: core.Sanitize(issue.Title), Status: core.Sanitize(issue.Status)}, nil
}

// answered reports that bd printed the answer of a write that succeeded. It prints one only once the change is saved,
// so an exit code after it is about a later step (the automatic export, a git add that met a locked index).
func answered(a []string, out []byte) bool {
	if a[0] == "dep" || a[0] == "comment" {
		_, err := edgeOrCommentResult(a, out)
		return err == nil
	}
	i, _ := decodeIssue(out)
	return i.ID != "" && (a[0] == "create" || i.ID == a[1])
}

// savedThenFailed is the outcome of a write that was answered and then exited with an error.
func savedThenFailed(a []string, exit int, out, errOut []byte) error {
	why, line := bdSays(errOut, out)
	if why = core.Sanitize(why); why == "" {
		why = line
	}
	if why != "" {
		why = " (" + why + ")"
	}
	check := "check the task before retrying"
	switch a[0] { // neither is idempotent: a retry would add a second one
	case "comment":
		check = "check the task's comments before retrying"
	case "create":
		check = "check the tracker for the new task before retrying"
	}
	return core.UnknownOutcome(fmt.Sprintf("bd answered that the change was saved, then exited %d%s: %s", exit, why, check))
}

// checkEdit verifies a label, assignee or priority write against bd's answer: exit 0 with an issue that
// does not show the edit is acknowledged but doubtful, so it is reported as written-but-different, never
// as "not applied".
func checkEdit(a []string, dir string, i issueJSON) error {
	a, _ = stripDir(a, dir)
	if len(a) == 0 || a[0] != "update" {
		return nil
	}
	for _, f := range a {
		switch {
		case strings.HasPrefix(f, "--add-label="):
			if !slices.Contains(i.Labels, strings.TrimPrefix(f, "--add-label=")) {
				return core.AppliedMismatch("written, but bd's answer does not list the label: check the task")
			}
		case strings.HasPrefix(f, "--remove-label="):
			if slices.Contains(i.Labels, strings.TrimPrefix(f, "--remove-label=")) {
				return core.AppliedMismatch("written, but bd's answer still lists the label: check the task")
			}
		case strings.HasPrefix(f, "--assignee="):
			if want := strings.TrimPrefix(f, "--assignee="); i.Assignee != want {
				return core.AppliedMismatch("written, but bd's answer shows another assignee: check the task")
			}
		case strings.HasPrefix(f, "--priority="):
			if want := strings.TrimPrefix(f, "--priority="); fmt.Sprint(i.Priority) != want {
				return core.AppliedMismatch("written, but bd's answer shows another priority: check the task")
			}
		}
	}
	return nil
}

// edgeOrCommentResult reads bd's answer to `dep add|remove` ({issue_id, depends_on_id, status}) or
// `comment` ({id, issue_id, text}) and holds it to the ids that were asked for.
func edgeOrCommentResult(a []string, out []byte) (core.TaskResult, error) {
	var o struct {
		ID        string `json:"id"`
		IssueID   string `json:"issue_id"`
		DependsOn string `json:"depends_on_id"`
		Status    string `json:"status"`
	}
	bad := core.UnknownOutcome("bd wrote but returned an unexpected answer: check the task; refresh before retrying")
	if json.Unmarshal(out, &o) != nil {
		return core.TaskResult{}, bad
	}
	if a[0] == "comment" {
		if o.IssueID != a[1] || o.ID == "" {
			return core.TaskResult{}, bad
		}
		return core.TaskResult{ID: core.Sanitize(o.IssueID), Status: "commented"}, nil
	}
	want := map[string]string{"add": "added", "remove": "removed"}[a[1]]
	if o.IssueID != a[2] || o.DependsOn != a[3] || o.Status != want {
		return core.TaskResult{}, bad
	}
	return core.TaskResult{ID: core.Sanitize(o.IssueID), Status: want}, nil
}

// wantedStatus is the status a write must leave the issue in: "" when the argv sets none.
func wantedStatus(a []string, dir string) string {
	a, _ = stripDir(a, dir)
	if len(a) == 0 {
		return ""
	}
	switch a[0] {
	case "close":
		return "closed"
	case "reopen":
		return "open"
	case "update":
		for _, f := range a {
			if v, ok := strings.CutPrefix(f, "--status="); ok {
				return v
			}
		}
	}
	return ""
}

// firstLine is the first non-empty line of bd's plain-text output, sanitized and cut to 120 characters
// ("" when there is none or it looks like JSON, which decodeIssue already handled).
func firstLine(b []byte) string {
	for _, l := range strings.Split(string(b), "\n") {
		if t := strings.TrimSpace(l); strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
			return ""
		}
		l = strings.Join(strings.Fields(core.Sanitize(l)), " ")
		if l == "" {
			continue
		}
		if r := []rune(l); len(r) > 120 {
			l = string(r[:119]) + "…"
		}
		return l
	}
	return ""
}

func unknownOutcome() error {
	return core.UnknownOutcome("bd timed out; refresh before retrying")
}

// unknownOutcomeFor words the unknown outcome of a write: a comment is not idempotent, so a retry could
// post it twice.
func unknownOutcomeFor(a []string, dir string) error {
	if v, _ := stripDir(a, dir); len(v) > 0 && v[0] == "comment" {
		return core.UnknownOutcome("bd timed out; the comment may or may not have been added: check the task's comments before retrying")
	}
	return unknownOutcome()
}

// decodeIssue reads bd's `--json` answer: a bare issue, a one-element array, or an error
// object. Anything else yields an empty issue.
func decodeIssue(out []byte) (issueJSON, string) {
	var many []issueJSON
	if json.Unmarshal(out, &many) == nil {
		if len(many) == 1 {
			return many[0], ""
		}
		return issueJSON{}, ""
	}
	var o struct {
		issueJSON
		Error string `json:"error"`
	}
	if json.Unmarshal(out, &o) != nil {
		return issueJSON{}, ""
	}
	return o.issueJSON, o.Error
}

// requestedID is the issue id an update or close names ("" for create).
func requestedID(a []string, dir string) string {
	a, _ = stripDir(a, dir)
	if len(a) >= 2 && (a[0] == "update" || a[0] == "close" || a[0] == "reopen") {
		return a[1]
	}
	return ""
}

// Export reads every issue, dependencies included, as JSONL (`bd --readonly export`, stdout only).
// The graph engine uses it when the tracker keeps no .beads/issues.jsonl, which is bd's default.
// Stdout is capped at ExportMaxOut: past it the error wraps core.ErrOutputTooLarge. A failure
// carries the tail of bd's stderr, sanitized, so Doctor can say why.
func (m *Module) Export(ctx context.Context) ([]byte, error) {
	if m.noTracker() {
		if len(m.Found().Projects) > 0 {
			return nil, core.ErrInsightsPerProject // every tracker is shown together; the graph is per project
		}
		return nil, errNoTracker
	}
	return m.exportOf(ctx, m.TrackerDir())
}

// exportOf is Export of the tracker at dir.
func (m *Module) exportOf(ctx context.Context, dir string) ([]byte, error) {
	args := dirArgs(dir, readExport...)
	if !readAllowed(args, dir) {
		return nil, fmt.Errorf("bd %q is not allowed: reads are fixed", args)
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(parent, m.exportWait)
	defer cancel()
	var out, errOut []byte
	var exit int
	var err error
	if sr, ok := m.o.ExportRunner.(core.SplitRunner); ok {
		out, errOut, exit, err = sr.RunSplit(ctx, m.Bin(), args...)
	} else {
		out, exit, err = m.o.ExportRunner.Run(ctx, m.Bin(), args...)
	}
	err = ownDeadline(parent, ctx, m.exportWait, err)
	switch {
	case errors.Is(err, core.ErrOutputTooLarge) || len(out) >= ExportMaxOut:
		return nil, fmt.Errorf("bd export: %w", core.ErrOutputTooLarge)
	case errors.Is(err, core.ErrTimedOut):
		return nil, fmt.Errorf("bd timed out exporting the tracker: %w", core.ErrTimedOut)
	case errors.Is(err, core.ErrCanceled): // typed, as a timeout is: the caller ran out of time, the tracker is not at fault
		return nil, fmt.Errorf("bd export could not run: %w", err)
	case err != nil:
		return nil, fmt.Errorf("bd export could not run: %s", core.Sanitize(err.Error()))
	case exit != 0:
		return nil, fmt.Errorf("bd export exited %d%s", exit, stderrTail(errOut))
	}
	return out, nil
}

// stderrTail is ": <last 200 characters of stderr>", sanitized, or "" when there is none.
func stderrTail(b []byte) string {
	s := strings.Join(strings.Fields(core.Sanitize(string(b))), " ")
	if s == "" {
		return ""
	}
	if r := []rune(s); len(r) > 200 {
		s = "..." + string(r[len(r)-200:])
	}
	return ": " + s
}

// ReadTask re-reads one issue (`bd --readonly show ID --json`) so a confirm screen can show
// what is there now. The id must match the one asked for.
func (m *Module) ReadTask(ctx context.Context, id string) (core.Task, error) {
	return m.readTask(ctx, m.TrackerDir(), id)
}

func (m *Module) readTask(ctx context.Context, dir, id string) (core.Task, error) {
	if !core.TaskIDRE.MatchString(id) {
		return core.Task{}, fmt.Errorf("invalid issue id %q", id)
	}
	out, errOut, exit, err := m.readSplit(ctx, dir, []string{"--readonly", "show", id, "--json"})
	if errors.Is(err, core.ErrTimedOut) || errors.Is(err, core.ErrCanceled) { // typed, so the caller can say "try again"
		return core.Task{}, fmt.Errorf("bd show could not run: %w", err)
	}
	if err != nil {
		return core.Task{}, fmt.Errorf("bd show could not run: %s", core.Sanitize(err.Error()))
	}
	if exit != 0 {
		// bd's own words when it gave a reason other than a missing issue (a locked database is not a missing one).
		bare := fmt.Sprintf("bd show exited %d", exit)
		if why := readFailed("bd show", out, errOut, exit, nil); why.Error() != bare && !saysNotFound(out, errOut) {
			return core.Task{}, why
		}
		return core.Task{}, fmt.Errorf("%s: issue not found?", bare)
	}
	i, _ := decodeIssue(out)
	if i.ID != id {
		return core.Task{}, errors.New("bd show returned a different issue")
	}
	t := core.Task{ID: core.Sanitize(i.ID), Title: core.Sanitize(i.Title), Status: core.Sanitize(i.Status),
		Priority: i.Priority, Type: core.Sanitize(i.Type), Assignee: core.Sanitize(i.Assignee), UpdatedAt: core.Sanitize(i.UpdatedAt)}
	for _, l := range i.Labels {
		t.Labels = append(t.Labels, core.Sanitize(l))
	}
	for _, d := range i.Dependencies {
		if d.Type == "blocks" || d.Type == "conditional-blocks" {
			t.DependsOn = append(t.DependsOn, core.Sanitize(d.ID))
		}
	}
	return t, nil
}

// notFoundRE is how bd names a missing issue. A bare "not found" is not enough: "database not found" is a broken
// tracker, not a missing task.
var notFoundRE = regexp.MustCompile(`(?i)\bno (such )?issues?\b|\bissue\b.*\bnot found\b`)

// saysNotFound reports that bd's answer to a failed show names a missing issue.
func saysNotFound(outs ...[]byte) bool { return slices.ContainsFunc(outs, notFoundRE.Match) }

// initTimeout is longer than a read: bd init creates a git repository and a database.
const initTimeout = 60 * time.Second

// runInit creates the managed workspace: the folder (private), then `bd init` run inside it,
// then a check that a tracker really appeared. Only then does Tasks switch to it and the
// config remember it. An init that may have run but cannot be confirmed is an unknown outcome.
func (m *Module) runInit(ctx context.Context, argv []string) (core.TaskResult, error) {
	dir := m.InitDir()
	if err := m.writeBlocked(); err != nil {
		return core.TaskResult{}, err
	}
	if dir == "" {
		return core.TaskResult{}, errors.New("refused: bd init is only allowed in the managed workspace, and none is offered")
	}
	if _, err := os.Stat(filepath.Join(dir, ".beads")); err == nil && !core.HasOwnTracker(dir) {
		return core.TaskResult{}, fmt.Errorf("half-created workspace at %s (a .beads folder without metadata.json): run `%s setup --repair` to set it aside when nothing else of yours is in that folder", dir, brand.Name)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return core.TaskResult{}, fmt.Errorf("could not create %s: %s", dir, core.Sanitize(err.Error()))
	}
	run := core.Runner(core.ExecRunner{Dir: dir, Timeout: max(m.o.Timeout, initTimeout), Scrub: core.ScrubBeadsEnv})
	if m.o.InitRunner != nil {
		run = m.o.InitRunner(dir)
	}
	ctx, cancel := context.WithTimeout(ctx, max(m.o.Timeout, initTimeout))
	defer cancel()
	_, exit, err := run.Run(ctx, m.Bin(), argv...)
	if err != nil {
		if errors.Is(err, core.ErrNotStarted) { // bd init never ran: nothing to check in the folder
			return core.TaskResult{}, err
		}
		if errors.Is(err, core.ErrTimedOut) || errors.Is(err, core.ErrCanceled) {
			return core.TaskResult{}, core.UnknownOutcome("bd init timed out; check " + dir + " before retrying")
		}
		if errors.Is(err, exec.ErrWaitDelay) { // it exited 0
			return core.TaskResult{}, core.UnknownOutcome("bd init finished but did not close its output; check " + dir + " before retrying")
		}
		return core.TaskResult{}, fmt.Errorf("bd init could not run: %s", core.Sanitize(err.Error()))
	}
	if exit < 0 { // killed by a signal: it may have written first
		return core.TaskResult{}, core.UnknownOutcome("bd init was killed before it finished; check " + dir + " before retrying")
	}
	if exit != 0 {
		if _, err := os.Lstat(filepath.Join(dir, ".beads")); err == nil { // it failed, but not before leaving files
			return core.TaskResult{}, core.UnknownOutcome(fmt.Sprintf("bd init exited %d and there is a .beads folder in %s: it may be partly set up; check it before retrying", exit, dir))
		}
		return core.TaskResult{}, fmt.Errorf("bd init exited %d: nothing was set up (see `bd init` in %s)", exit, dir)
	}
	if !core.HasOwnTracker(dir) {
		return core.TaskResult{}, core.UnknownOutcome("bd init exited 0 but no tracker appeared in " + dir + "; check it before retrying")
	}
	m.dirMu.Lock()
	if m.o.Ref != nil {
		m.o.Ref.Set(dir)
	} else {
		m.o.Dir = dir
	}
	m.o.InitDir = ""
	m.dirMu.Unlock()
	if m.o.OnInit != nil {
		if err := m.o.OnInit(dir); err != nil {
			return core.TaskResult{}, core.AppliedMismatch(fmt.Sprintf("the workspace was created in %s but could not be remembered (%s): run `abacus config set tracker_dir %s`", dir, core.Sanitize(err.Error()), dir))
		}
	}
	return core.TaskResult{ID: brand.Name, Title: "fleet workspace in " + dir, Status: "initialized"}, nil
}

// DiscoverProjects lists the trackers below roots (and the extra single ones) for the global view.
func (m *Module) DiscoverProjects(roots, extra []string) core.ProjectDiscovery {
	return core.DiscoverProjects(roots, extra)
}

// SourceFor reads one project's tracker with the same binary and runners as this module, read only (a
// snapshot is `bd --readonly export`). The project's directory is validated again here, so a folder swapped
// for a link since the scan is refused.
func (m *Module) SourceFor(p core.Project) core.TaskSource {
	m.dirMu.RLock()
	o := m.o
	m.dirMu.RUnlock()
	o.Ref, o.Dir, o.InitDir, o.ConfigMissing, o.OnInit = nil, p.Dir, "", "", nil
	c := New(o)
	c.SetFound(m.Located())
	return projectSource{m: c, p: p}
}

type projectSource struct {
	m *Module
	p core.Project
}

func (s projectSource) Snapshot(ctx context.Context) (core.TaskSnapshot, error) {
	if _, err := core.ValidateTrackerDir(s.p.Dir); err != nil {
		return core.TaskSnapshot{}, err
	}
	snap, err := s.m.Snapshot(ctx)
	snap.Tracker = s.p.Name
	return snap, err
}

// Fingerprint is the project's change check (no process), so the global view reads only trackers that changed.
func (s projectSource) Fingerprint(ctx context.Context) (string, error) { return s.m.Fingerprint(ctx) }
