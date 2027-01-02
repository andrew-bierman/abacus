// Package lambe is the umbrella's first module. It composes Lambe only through
// `lambe version --json`, `lambe doctor -json` and the read-only state API.
package lambe

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Options configure the module. Every field has a production default, and every process
// boundary is injectable so tests never reach a real Lambe, daemon, Rex or terminal.
type Options struct {
	Bin        string // explicit lambe binary; empty means look it up on PATH
	LookPath   func(string) (string, error)
	Runner     core.Runner
	StateDir   string // empty means Lambe's documented default
	Selector   Selector
	ConfigPath string // passed to `lambe doctor -config`
	PeersPath  string // opt-in Tailscale peer config; empty means ABACUS_LAMBE_PEERS or lambe-peers.json
	Identity   func(int) (string, error)
	PidAlive   func(int) bool
	Timeout    time.Duration
	Now        func() time.Time // clock for the tracker cache; nil means time.Now
	Demo       bool
	// AdapterArgv is the factory.v1 adapter (internal/app.LambeAdapterArgv) Queues
	// reads through when it answers; empty means the in-process read only.
	AdapterArgv []string
	// InitRunner runs `lambe init` with dir as its working directory; nil means a real process.
	InitRunner func(dir string) core.Runner
}

// config is the Lambe config the module reads, and whether it is the abacus-owned one that a
// confirmed setup step wrote.
func (m *Module) config() (path string, owned bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.o.ConfigPath, m.ownedCfg
}

func (m *Module) selector() Selector {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.o.Selector
}

// SetConfigPath points the module at a config (after setup wrote one).
func (m *Module) SetConfigPath(path string) {
	m.mu.Lock()
	m.o.ConfigPath, m.o.Selector.ConfigPath, m.ownedCfg = path, path, true
	m.guideKnown = false
	m.mu.Unlock()
}

// trackerTTL bounds how often the degraded read spawns `lambe status -json` while polled.
const trackerTTL = 15 * time.Second

// Module implements core.Module for Lambe.
type Module struct {
	core.Locator
	o Options
	// act runs the one command that writes: `lambe act`. Everything else goes through the read-only o.Runner.
	act core.Runner

	hostsMu sync.Mutex
	hostsAt time.Time
	hosts   []hostQueue
	// hostsStale drops the cached read after an apply, so the refresh shows what it did.
	hostsStale atomic.Bool

	mu              sync.Mutex
	actBin          string      // the binary known to have `act`
	cached          string      // cached `lambe state-dir -json` answer
	tried           bool        // the state-dir command gave a definite answer since Detect
	stateDirProbing bool        // a `lambe state-dir -json` subprocess is in flight
	ownedCfg        bool        // the config was written by abacus's setup step
	guide           *core.Guide // cached config check, see Guide
	guideAt         time.Time
	guideKnown      bool // guide holds an answer (nil means: nothing to set up)
	guideUnsure     bool // the last probe gave no report: guide is the answer before it, asked again after guideTTL
	guideProbing    bool // a doctor probe is in flight
	// The tracker answer (view or failure) is cached until trackerAt+trackerTTL.
	tracker        View
	trackerAt      time.Time
	trackerKnown   bool // tracker holds a settled answer (success or failure)
	trackerOK      bool // the settled answer had a usable tracker view
	trackerProbing bool // a `lambe status -json` subprocess is in flight
	trackerAsked   bool // `lambe status` was run at least once
}

// allowedArgv is the whole set of lambe argvs this module may run, all read-only:
// version --json, state-dir -json, global --json [--state-dir DIR], and doctor/status -json with an
// optional -config FILE, `help act` and the hosts read of hostsArgv.
func allowedArgv(a []string) bool {
	if len(a) < 2 {
		return false
	}
	switch a[0] {
	case "version":
		return len(a) == 2 && a[1] == "--json"
	case "state-dir":
		return len(a) == 2 && a[1] == "-json"
	case "help":
		return len(a) == 2 && a[1] == "act"
	case "global":
		if isHostsArgv(a) {
			return true
		}
		return a[1] == "--json" && (len(a) == 2 || len(a) == 4 && a[2] == "--state-dir" && a[3] != "")
	case "doctor", "status":
		return a[1] == "-json" && (len(a) == 2 || len(a) == 4 && a[2] == "-config" && a[3] != "")
	}
	return false
}

// readOnly rejects any argv outside allowedArgv before it reaches the real runner.
type readOnly struct{ inner core.Runner }

func (r readOnly) Run(ctx context.Context, name string, args ...string) ([]byte, int, error) {
	if !allowedArgv(args) {
		return nil, -1, fmt.Errorf("lambe %q is not allowed: this module is read-only", args)
	}
	return r.inner.Run(ctx, name, args...)
}

// DefaultStateDir is Lambe's own default (its ResolveStateDir), used only when `lambe state-dir -json`
// is unavailable: $LAMBE_STATE_DIR, else ~/.local/state/lambe. Lambe never reads XDG_STATE_HOME.
func DefaultStateDir() string {
	if d := os.Getenv("LAMBE_STATE_DIR"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "lambe-state"
	}
	return filepath.Join(home, ".local", "state", "lambe")
}

// maxToolOut caps what one lambe command may print, the same bound as a state API body.
const maxToolOut = 4 << 20

// New returns a Lambe module with defaults filled in.
func New(o Options) *Module {
	if o.LookPath == nil {
		o.LookPath = exec.LookPath
	}
	if o.Runner == nil {
		o.Runner = core.ExecRunner{Scrub: core.ScrubBeadsEnv, MaxOut: maxToolOut}
	}
	act := o.Runner
	o.Runner = readOnly{inner: o.Runner}
	return &Module{o: o, act: act}
}

func (m *Module) ID() string   { return "lambe" }
func (m *Module) Name() string { return "Lambe" }

type versionInfo struct {
	Version    string `json:"version"`
	APIVersion int    `json:"api_version"`
}

func (m *Module) Detect(ctx context.Context) core.Detection {
	if m.o.Demo {
		return core.Detection{State: core.Ready, Version: "demo", APIVersion: SupportedAPIVersion, Source: core.SourceDemo}
	}
	f, absent := core.LocateFound("lambe", m.o.Bin, m.o.LookPath)
	bin := f.Bin
	if absent != "" {
		return core.Detection{State: core.Absent, Detail: absent, Configured: m.o.Bin != ""}
	}
	out, exit, err := m.o.Runner.Run(ctx, bin, "version", "--json")
	if p := core.AddonExecProblem(bin, exit, err); p != "" {
		return core.Detection{State: core.Broken, Detail: p}
	}
	if err != nil {
		return core.Detection{State: core.Broken, Detail: "Queues could not report its version: " + core.Sanitize(err.Error())}
	}
	if exit != 0 {
		return core.Detection{State: core.Broken, Detail: fmt.Sprintf("Queues version check exited %d", exit)}
	}
	var v versionInfo
	if json.Unmarshal(out, &v) != nil || v.Version == "" {
		return core.Detection{State: core.Incompatible, Detail: "Queues version check: unreadable output"}
	}
	if v.APIVersion != SupportedAPIVersion {
		return core.Detection{State: core.Incompatible, Version: v.Version, APIVersion: v.APIVersion,
			Detail: fmt.Sprintf("api_version %d unsupported (supported: %d)", v.APIVersion, SupportedAPIVersion)}
	}
	m.mu.Lock()
	m.SetFound(f)
	m.cached, m.tried = "", false
	m.tracker, m.trackerAt, m.trackerKnown, m.trackerOK = View{}, time.Time{}, false, false
	m.mu.Unlock()
	return core.Detection{State: core.Ready, Version: v.Version, APIVersion: v.APIVersion}
}

func (m *Module) Doctor(ctx context.Context) []core.Check {
	if m.o.Demo {
		return []core.Check{{Name: "demo", Status: core.StatusOK, Detail: "fixture data, no daemon contacted"}}
	}
	args := []string{"doctor", "-json"}
	cfg, fromUnit := m.checkedConfig()
	if cfg != "" {
		args = append(args, "-config", cfg)
	}
	// Lambe exits 1 when a check fails but still prints the report; both are normal here.
	out, exit, err := m.o.Runner.Run(ctx, m.Bin(), args...)
	checks := humanChecks(ctx, core.ReadDoctor("lambe", out, exit, err))
	if own, _ := m.config(); fromUnit && own != cfg {
		checks = append(checks, core.Check{Name: "service config", Status: core.StatusOK, Detail: "checked the Queues config the background service runs, which is not the one Abacus set up"})
	}
	return checks
}

// stateDir resolves where descriptors live: an explicit option wins, then the answer from
// `lambe state-dir -json` (cached once it succeeds), then the documented default. The
// command runs only for a detected binary.
func (m *Module) stateDir(ctx context.Context) string {
	if m.o.StateDir != "" {
		return m.o.StateDir
	}
	bin := m.Bin()
	m.mu.Lock()
	if m.cached != "" {
		d := m.cached
		m.mu.Unlock()
		return d
	}
	// A query already in flight, a settled answer, or no binary means no new subprocess.
	// Never wait for the in-flight one while holding the lock.
	if bin == "" || m.tried || m.stateDirProbing {
		m.mu.Unlock()
		return DefaultStateDir()
	}
	m.stateDirProbing = true
	m.mu.Unlock()

	var out struct {
		StateDir string `json:"state_dir"`
	}
	b, exit, err := m.o.Runner.Run(ctx, bin, "state-dir", "-json")
	// err == nil means the command actually answered (even a non-zero exit or bad body).
	// A timeout, cancellation or exec failure is not definite, so a later call may retry.
	definite := err == nil
	ok := definite && exit == 0 && json.Unmarshal(b, &out) == nil &&
		filepath.IsAbs(out.StateDir) && core.Sanitize(out.StateDir) == out.StateDir

	m.mu.Lock()
	m.stateDirProbing = false
	if definite {
		m.tried = true
	}
	if ok {
		m.cached = out.StateDir
	}
	d := m.cached
	m.mu.Unlock()
	if d != "" {
		return d
	}
	return DefaultStateDir()
}

// Read fetches the live view from local descriptors and explicitly configured peers. A failure
// is an error: ErrNoDaemon and ErrAmbiguous are sentinels callers can match with errors.Is.
// When no local daemon is live and no peer answers, it tries the tracker-only `lambe status
// -json` and returns a View labelled SourceTracker; if that also fails the ErrNoDaemon
// sentinel (or the peer failure when peers were configured) is returned. Decoded text is
// sanitized; secrets are never included in errors or notes.
func (m *Module) Read(ctx context.Context) (View, error) {
	if m.o.Demo {
		v, err := demoView()
		if err != nil {
			return View{}, fmt.Errorf("demo fixtures unreadable: %w", err)
		}
		sanitizeView(&v)
		return v, nil
	}
	opts := DiscoverOptions{StateDir: m.stateDir(ctx), Selector: m.selector(), Identity: m.o.Identity, PidAlive: m.o.PidAlive}
	descs, bad := discover(opts)
	noLocal := len(descs) == 0

	peers, peerCfgErr := m.loadPeers()
	srcs := make([]stateSource, 0, len(descs)+len(peers))
	for i := range descs {
		srcs = append(srcs, stateSource{desc: &descs[i]})
	}
	for i := range peers {
		srcs = append(srcs, stateSource{peer: &peers[i]})
	}
	v, firstErr := m.readSources(ctx, srcs)
	if v.Daemons == 0 {
		if noLocal {
			if tv, ok := m.readTracker(ctx); ok {
				if peerCfgErr != "" {
					tv.Notes = append(tv.Notes, peerCfgNote(peerCfgErr))
				}
				if len(peers) > 0 && firstErr != nil {
					tv.Skipped, tv.SkippedErr = len(peers), core.Sanitize(firstErr.Error())
				}
				addUnread(&tv, bad)
				return tv, nil
			}
		}
		if firstErr != nil {
			return View{}, firstErr
		}
		if len(bad) > 0 {
			return View{}, errors.New(bad[0])
		}
		return View{}, ErrNoDaemon
	}
	addUnread(&v, bad)
	// A single selected local daemon is not a merge; keep its historical Daemons == 0.
	if len(peers) == 0 && len(descs) == 1 && v.Daemons == 1 && len(bad) == 0 {
		v.Daemons = 0
	}
	if peerCfgErr != "" {
		v.Notes = append(v.Notes, peerCfgNote(peerCfgErr))
	}
	return v, nil
}

// addUnread counts the daemons whose descriptor says nothing usable.
func addUnread(v *View, bad []string) {
	if len(bad) == 0 {
		return
	}
	v.Skipped += len(bad)
	v.SkippedErr = cmp.Or(v.SkippedErr, core.Sanitize(bad[0]))
}

func peerCfgNote(err string) string {
	return "configured Lambe peers ignored: " + core.Sanitize(err)
}

// loadPeers reads the opt-in peer config. An invalid or insecure file disables peers (the local
// view still works) and is returned as a note, never as a hard failure.
func (m *Module) loadPeers() ([]Peer, string) {
	path := m.o.PeersPath
	if path == "" {
		path = DefaultPeersPath()
	}
	peers, err := LoadPeers(path)
	if err != nil {
		return nil, err.Error()
	}
	return peers, ""
}

// stateSource is one daemon to read: a local descriptor or an explicitly configured peer.
type stateSource struct {
	desc *Descriptor
	peer *Peer
}

// maxConcurrentSources caps simultaneous daemon/peer state-API reads so a large peer list
// never spawns unbounded concurrent dials on an oversubscribed host.
const maxConcurrentSources = 8

// readSources reads every source with bounded concurrency and merges their views. A source that
// cannot be read is counted in Skipped, with why; the read fails only when none can be read.
func (m *Module) readSources(ctx context.Context, srcs []stateSource) (View, error) {
	if len(srcs) == 0 {
		return View{}, nil
	}
	if len(srcs) == 1 {
		v, err := m.readSource(ctx, srcs[0])
		if err != nil {
			return View{}, err
		}
		v.Daemons = 1
		sanitizeView(&v)
		return v, nil
	}
	type result struct {
		v   View
		err error
	}
	results := make([]result, len(srcs))
	sem := make(chan struct{}, min(len(srcs), maxConcurrentSources))
	var wg sync.WaitGroup
	for i := range srcs {
		sem <- struct{}{}
		wg.Add(1)
		go func(i int) {
			defer func() {
				<-sem
				wg.Done()
			}()
			results[i].v, results[i].err = m.readSource(ctx, srcs[i])
		}(i)
	}
	wg.Wait()

	var totalRuns, totalNeedsHuman, totalRows, totalHistory int
	for i := range results {
		if results[i].err == nil {
			totalRuns += len(results[i].v.Snapshot.Runs)
			totalNeedsHuman += len(results[i].v.Snapshot.NeedsHuman)
			totalRows += len(results[i].v.Queue.Rows)
			totalHistory += len(results[i].v.History.Runs)
		}
	}

	var out View
	var firstErr error
	for i := range results {
		r := &results[i]
		if r.err != nil {
			out.Skipped++
			if firstErr == nil {
				firstErr = r.err
			}
			continue
		}
		v := &r.v
		if out.Daemons == 0 {
			out.Snapshot = v.Snapshot
			out.Queue = v.Queue
			out.History = v.History
			out.Snapshot.Runs, out.Snapshot.NeedsHuman = nil, nil
			out.Queue.Rows, out.History.Runs = nil, nil
			if totalRuns > 0 {
				out.Snapshot.Runs = make([]Run, 0, totalRuns)
			}
			if totalNeedsHuman > 0 {
				out.Snapshot.NeedsHuman = make([]NeedsHuman, 0, totalNeedsHuman)
			}
			if totalRows > 0 {
				out.Queue.Rows = make([]QueueRow, 0, totalRows)
			}
			if totalHistory > 0 {
				out.History.Runs = make([]HistoryRun, 0, totalHistory)
			}
		}
		out.LocalNames = append(out.LocalNames, v.LocalNames...)
		if out.Queue.AsOf == "" && v.Queue.AsOf != "" {
			out.Queue.AsOf = v.Queue.AsOf
		}
		if out.History.AsOf == "" && v.History.AsOf != "" {
			out.History.AsOf = v.History.AsOf
		}
		if out.QueueErr == "" {
			out.QueueErr = v.QueueErr
		}
		if out.HistoryErr == "" {
			out.HistoryErr = v.HistoryErr
		}
		out.Daemons++
		for _, n := range v.Notes {
			if !slices.Contains(out.Notes, n) {
				out.Notes = append(out.Notes, n)
			}
		}
		out.Snapshot.Runs = append(out.Snapshot.Runs, v.Snapshot.Runs...)
		out.Snapshot.NeedsHuman = append(out.Snapshot.NeedsHuman, v.Snapshot.NeedsHuman...)
		out.Queue.Rows = append(out.Queue.Rows, v.Queue.Rows...)
		out.History.Runs = append(out.History.Runs, v.History.Runs...)
	}
	if out.Daemons == 0 {
		if firstErr != nil {
			return View{}, firstErr
		}
		return View{}, ErrNoDaemon
	}
	if firstErr != nil {
		out.SkippedErr = firstErr.Error()
	}
	sanitizeView(&out)
	return out, nil
}

// readSource reads one daemon's snapshot first (so an unreachable peer fails in one attempt),
// then reads queue and history concurrently as best-effort supplements.
func (m *Module) readSource(ctx context.Context, s stateSource) (View, error) {
	var c *Client
	var err error
	label := ""
	if s.desc != nil {
		c, err = NewClient(*s.desc, m.o.Timeout)
	} else {
		c, err = NewPeerClient(*s.peer, m.o.Timeout)
		label = s.peer.Name
	}
	if err != nil {
		return View{}, wrapSourceErr(label, err)
	}
	snap, err := c.Snapshot(ctx)
	if err != nil {
		return View{}, wrapSourceErr(label, err)
	}
	// Preserve per-host attribution before runs from multiple daemons are concatenated.
	machine := snap.Daemon.Machine
	if machine == "" {
		machine = label
	}
	if machine != "" {
		for i := range snap.Runs {
			if snap.Runs[i].Machine == "" {
				snap.Runs[i].Machine = machine
			}
		}
	}
	readWholeApprovals(ctx, c, snap.NeedsHuman)
	v := View{Snapshot: snap}
	var qErr, hErr error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		v.Queue, qErr = c.Queue(ctx)
	}()
	go func() {
		defer wg.Done()
		v.History, hErr = c.History(ctx)
	}()
	wg.Wait()
	if qErr != nil {
		v.QueueErr = wrapSourceErr(label, qErr).Error()
	}
	if hErr != nil {
		v.HistoryErr = wrapSourceErr(label, hErr).Error()
	}
	var origin core.Origin
	if s.desc != nil {
		origin.Instance = s.desc.Instance
		if machine != "" {
			v.LocalNames = []string{machine}
		}
	} else {
		origin.ReadOnly = ReadOnlyPeer
	}
	stampOrigin(&v, origin, machine)
	notes := healthNotes(v, m.now())
	if label != "" && len(notes) > 0 {
		prefix := "peer " + core.Sanitize(label) + ": "
		for i, n := range notes {
			notes[i] = prefix + n
		}
	}
	v.Notes = notes
	return v, nil
}

// readWholeApprovals puts back the end of an approval the state document cut short: the pull request
// and the commit that was approved are in it. One that cannot be read stays as it was.
func readWholeApprovals(ctx context.Context, c *Client, items []NeedsHuman) {
	const most = 10 // a read each
	n := 0
	for i := range items {
		cut, isCut := strings.CutSuffix(items[i].Detail, "…")
		if !isCut || !strings.HasPrefix(cut, core.ApprovedPrefix) || n == most {
			continue
		}
		n++
		if all, err := c.LastGate(ctx, items[i].Issue); err == nil && strings.HasPrefix(all, cut) {
			items[i].Detail = all
		}
	}
}

// stampOrigin writes on every row which daemon it is from, and the repository that daemon works in. It
// runs before the text is sanitized, while the parts of a split are still one a line.
func stampOrigin(v *View, origin core.Origin, machine string) {
	_, repo, _ := strings.Cut(v.Snapshot.Daemon.Actor, "/") // one daemon a repository: lambe@machine/repo
	for i := range v.Snapshot.Runs {
		v.Snapshot.Runs[i].Origin, v.Snapshot.Runs[i].Repo = origin, repo
	}
	for i := range v.Snapshot.NeedsHuman {
		x := &v.Snapshot.NeedsHuman[i]
		x.Origin, x.Machine, x.Repo, x.Parts = origin, machine, repo, core.SplitParts(x.Reason)
	}
	for i := range v.Queue.Rows {
		v.Queue.Rows[i].Origin, v.Queue.Rows[i].Machine = origin, machine
	}
}

func wrapSourceErr(peerName string, err error) error {
	if peerName == "" {
		return err
	}
	return fmt.Errorf("peer %s: %w", core.Sanitize(peerName), err)
}

func (m *Module) now() time.Time {
	if m.o.Now != nil {
		return m.o.Now()
	}
	return time.Now()
}

// staleTickFloor is the least loop-heartbeat age reported as stale. Lambe's own doctor fails the loop at
// about silence_timeout plus three ticks (10m30s by default), but the state API publishes neither value,
// only stall_after (5m by default): the bound here is six times that and never under 30 minutes, so a
// healthy daemon in a slow cycle is not flagged.
const staleTickFloor = 30 * time.Minute

// healthNotes are what a live daemon's own timestamps say is wrong with a read that otherwise worked:
// a loop heartbeat that stopped (a wedged loop behind a live PID) and a queue the daemon has not read
// yet. A missing or unreadable tick_at (an older daemon) says nothing.
func healthNotes(v View, now time.Time) []string {
	var notes []string
	if at, err := time.Parse(time.RFC3339, v.Snapshot.TickAt); err == nil {
		limit := max(staleTickFloor, 6*time.Duration(v.Snapshot.StallAfterSeconds)*time.Second)
		if age := now.Sub(at); age > limit {
			notes = append(notes, fmt.Sprintf("the supervisor loop last ticked %s ago: it may be wedged, so this view may be stale", age.Round(time.Second)))
		}
	}
	if v.QueueErr == "" && v.Queue.AsOf == "" && len(v.Queue.Rows) == 0 {
		notes = append(notes, "queue not read yet: the supervisor has not read its queue, so an empty queue is not known to be empty")
	}
	return notes
}

// readMerged reads every daemon and concatenates their runs, queues, attention items and history. A daemon
// that cannot be read is counted in Skipped, with why; the read fails only when none can be read.
// shortcut: ids are not qualified per daemon, so two daemons holding the same id show it twice; pass
// --lambe-config to look at one.
func (m *Module) readMerged(ctx context.Context, ds []Descriptor) (View, error) {
	if len(ds) == 0 { // the daemons exited between the two discoveries: not an empty healthy read
		return View{}, ErrNoDaemon
	}
	srcs := make([]stateSource, len(ds))
	for i := range ds {
		srcs[i] = stateSource{desc: &ds[i]}
	}
	return m.readSources(ctx, srcs)
}

// readTracker reads `lambe status -json`: a documented subset (in-progress claims as runs,
// no phase, no queue, no daemon, pid 0). Any failure, wrong schema or trailing data means
// no view; nothing is inferred.
func (m *Module) readTracker(ctx context.Context) (View, bool) {
	bin := m.Bin()
	if bin == "" {
		return View{}, false
	}
	now := m.now
	cfg, _ := m.config() // before taking mu: config locks it too
	m.mu.Lock()
	if m.trackerKnown && now().Sub(m.trackerAt) < trackerTTL {
		v, ok := m.tracker, m.trackerOK
		m.mu.Unlock()
		return v, ok
	}
	if m.trackerProbing { // in flight: reuse the last settled answer without spawning or waiting
		v, ok := m.tracker, m.trackerOK
		m.mu.Unlock()
		return v, ok
	}
	m.trackerProbing, m.trackerAsked = true, true
	m.mu.Unlock()

	args := []string{"status", "-json"}
	if cfg != "" {
		args = append(args, "-config", cfg)
	}
	out, exit, err := m.o.Runner.Run(ctx, bin, args...)
	var v View
	ok := false
	if err == nil {
		v, ok = trackerView(out, exit)
	}
	m.mu.Lock()
	m.trackerProbing = false
	if unsettled(ctx, err) {
		// The probe was cut off, not answered: keep the last settled answer. A caller that gave up says
		// nothing about the command, so the next read asks again at once; a command that ran out its own
		// time (or could not start) with the caller still waiting is backed off for the TTL, or every
		// poll would block on the same hung command back to back.
		if ctx.Err() == nil {
			m.trackerAt, m.trackerKnown = now(), true
		}
		v, ok = m.tracker, m.trackerOK
		m.mu.Unlock()
		return v, ok
	}
	m.trackerAt, m.trackerKnown, m.trackerOK = now(), true, ok
	if ok {
		m.tracker = v
	} else {
		m.tracker = View{}
	}
	m.mu.Unlock()
	return v, ok
}

// trackerView reads the answer of `lambe status -json`. A config with several stores answers one document
// a store, and exits 1 when some could not be read: those are counted in Skipped, with why.
func trackerView(out []byte, exit int) (View, bool) {
	var d struct {
		Snapshot
		Stores []struct {
			Name     string    `json:"name"`
			Error    string    `json:"error"`
			Snapshot *Snapshot `json:"snapshot"`
		} `json:"stores"`
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	if dec.Decode(&d) != nil || d.SchemaVersion != 1 || dec.Decode(&struct{}{}) != io.EOF {
		return View{}, false
	}
	if exit != 0 && (exit != 1 || len(d.Stores) == 0) {
		return View{}, false
	}
	v := View{Snapshot: d.Snapshot, Source: SourceTracker}
	for _, s := range d.Stores {
		if s.Error != "" || s.Snapshot == nil || s.Snapshot.SchemaVersion != 1 {
			if v.Skipped++; v.SkippedErr == "" {
				v.SkippedErr = s.Name + ": " + cmp.Or(s.Error, "no snapshot abacus understands")
			}
			continue
		}
		one := View{Snapshot: *s.Snapshot}
		stampOrigin(&one, core.Origin{}, "")
		v.Snapshot.Runs = append(v.Snapshot.Runs, one.Snapshot.Runs...)
		v.Snapshot.NeedsHuman = append(v.Snapshot.NeedsHuman, one.Snapshot.NeedsHuman...)
	}
	v.Stores = len(d.Stores)
	sanitizeView(&v)
	return v, true
}

// trackerFailed is why a Lambe that is installed and set up told nothing at all: no daemon runs, and
// `lambe status` gave no answer either. It is nil when there is simply no factory here.
func (m *Module) trackerFailed(ctx context.Context) error {
	m.mu.Lock()
	failed := m.trackerAsked && !m.trackerOK // also one that is slow: abacus gave up, and knows nothing
	m.mu.Unlock()
	if !failed || m.Guide(ctx) != nil {
		return nil
	}
	return errors.New("no supervisor is running, and `lambe status` gave no answer")
}

// unsettled reports a command that was cancelled, timed out or never started: no answer about the tracker.
func unsettled(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	return ctx.Err() != nil || errors.Is(err, core.ErrCanceled) || errors.Is(err, core.ErrTimedOut) || errors.Is(err, core.ErrNotStarted) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func (m *Module) Status(ctx context.Context) core.Status {
	v, err := m.Read(ctx)
	if err != nil {
		return core.Status{Unavailable: core.Sanitize(err.Error())}
	}
	r := queuesReport(v, m.o.Demo)
	st := core.Status{Summary: r.Summarize()}
	if v.Source == SourceTracker {
		st.Source = SourceTracker
	}
	if len(r.Runs) > 0 {
		st.Lines = make([]string, 0, len(r.Runs))
		for _, x := range r.Runs {
			st.Lines = append(st.Lines, x.Line())
		}
	}
	return st
}

// Line is the one-line run summary every front-end shows.
func (r Run) Line() string {
	return core.QueueRun{Issue: r.Issue, State: core.ParseRunState(r.State), Phase: r.Phase, Stalled: r.Stalled}.Line()
}

func orUnknown(s string) string {
	if s == "" {
		return "?"
	}
	return s
}

// IsDemo reports whether the module reads fixtures instead of a live daemon.
func (m *Module) IsDemo() bool { return m.o.Demo }

// RexArgv is the command that hands a machine to Rex. A front-end decides how to run it,
// and only in response to an explicit user action.
func (m *Module) RexArgv(machine string) []string { return core.HandoffArgv("", machine) }

// Queues is the Queues domain read. The Source is provider-neutral: a demo is a snapshot,
// the tracker-only fallback is labelled as such, a live daemon read is live. When the
// factory.v1 adapter answers for the one live daemon, Queues comes from it; hosts,
// peers, multi-daemon merges and the tracker-only label stay in-process (the contract
// has no hosts or peers verb yet), as does any adapter failure.
func (m *Module) Queues(ctx context.Context) (core.QueuesReport, error) {
	if rep, ok := m.queuesFromAdapter(ctx); ok {
		return rep, nil
	}
	v, err := m.ReadFleet(ctx)
	if errors.Is(err, ErrNoDaemon) {
		if g := m.Guide(ctx); g != nil {
			return core.QueuesReport{}, &core.NeedsSetupError{Guide: *g}
		}
		return core.QueuesReport{}, &core.NotConnectedError{Reason: NoDaemonReason, HowToConnect: m.StartHint()}
	}
	if err != nil {
		return core.QueuesReport{}, errors.New(core.Sanitize(err.Error()))
	}
	return queuesReport(v, m.o.Demo), nil
}

// queuesFromAdapter reads Queues through the factory.v1 adapter, for the one
// live daemon only. It reports ok=false whenever the in-process read must
// answer instead: no adapter, hosts or peers configured (the contract has no
// hosts/peers verb, so their merge stays in-process), not exactly one live
// descriptor (zero is the tracker-only label, several is a merge), an
// adapter failure, or an all-empty answer (an idle daemon reads the same
// either way, and a dead one must keep its setup guide).
func (m *Module) queuesFromAdapter(ctx context.Context) (core.QueuesReport, bool) {
	if m.o.Demo || len(m.o.AdapterArgv) == 0 {
		return core.QueuesReport{}, false
	}
	if len(m.readHosts(ctx)) > 0 {
		return core.QueuesReport{}, false
	}
	if peers, _ := m.loadPeers(); len(peers) > 0 {
		return core.QueuesReport{}, false
	}
	descs := DiscoverAll(DiscoverOptions{StateDir: m.stateDir(ctx), Selector: m.selector(), Identity: m.o.Identity, PidAlive: m.o.PidAlive})
	if len(descs) != 1 {
		return core.QueuesReport{}, false
	}
	client := core.NewFactoryClient(m.o.AdapterArgv)
	runs, err := client.Runs(ctx)
	if err != nil {
		return core.QueuesReport{}, false
	}
	queue, err := client.Queue(ctx)
	if err != nil {
		return core.QueuesReport{}, false
	}
	history, err := client.History(ctx)
	if err != nil {
		return core.QueuesReport{}, false
	}
	attn, err := client.Attention(ctx)
	if err != nil {
		return core.QueuesReport{}, false
	}
	if len(runs.Runs) == 0 && len(queue.Queue) == 0 && len(history.History) == 0 && len(attn.Attention) == 0 {
		return core.QueuesReport{}, false
	}
	rep := core.QueuesReportFromAdapter(runs, queue, history, attn)
	// The adapter reads the state API, not the descriptor: stamp the one
	// live daemon's instance back on, as the in-process read did.
	for i := range rep.Runs {
		rep.Runs[i].Origin.Instance = descs[0].Instance
	}
	for i := range rep.Queue {
		rep.Queue[i].Origin.Instance = descs[0].Instance
	}
	for i := range rep.Attention {
		rep.Attention[i].Origin.Instance = descs[0].Instance
	}
	return rep, true
}

func skippedText(v View) string {
	what, total := "run daemons", v.Skipped+v.Daemons
	if v.Stores > 0 {
		what, total = "stores", max(v.Stores, v.Skipped)
	}
	return fmt.Sprintf("%d of %d %s could not be read: %s", v.Skipped, total, what, core.Sanitize(v.SkippedErr))
}

// unread is what is missing from a view that was read, or "". Work may wait there that nobody sees.
func unread(v View) string {
	var why []string
	if v.Skipped > 0 {
		why = append(why, skippedText(v))
	}
	if v.QueueErr != "" {
		why = append(why, "queue unavailable: "+core.Sanitize(v.QueueErr))
	}
	return strings.Join(why, "; ")
}

func queuesReport(v View, demo bool) core.QueuesReport {
	src := core.SourceLive
	switch {
	case demo:
		src = core.SourceSnapshot
	case v.Source == SourceTracker:
		src = core.SourceTracker
	}
	r := core.QueuesReport{Header: core.Header{Source: src}}
	var why []string
	switch {
	case demo:
		why = append(why, "demo data: fixtures, no live daemon")
	case v.Source == SourceTracker:
		why = append(why, "no live daemon: showing the tracker's in-progress claims only")
	}
	if v.HistoryErr != "" {
		why = append(why, "history unavailable: "+core.Sanitize(v.HistoryErr))
	}
	if v.QueueErr != "" {
		why = append(why, "queue unavailable: "+core.Sanitize(v.QueueErr))
	}
	if v.Skipped > 0 { // runs are missing from this view: never shown as healthy
		why = append(why, skippedText(v))
	}
	for _, n := range v.Notes {
		why = append(why, core.Sanitize(n))
	}
	r.Merged = v.Daemons // several healthy daemons are normal: the summary says so, and nothing is degraded
	r.Reason = strings.Join(why, "; ")
	r.OfflineHosts = v.Offline
	if len(v.Snapshot.Runs) > 0 {
		r.Runs = make([]core.QueueRun, 0, len(v.Snapshot.Runs))
		for _, x := range v.Snapshot.Runs {
			r.Runs = append(r.Runs, core.QueueRun{Issue: x.Issue, State: x.RunState(), Phase: x.Phase, Machine: x.Machine, Stalled: x.Stalled, Workflow: x.Workflow, Title: x.Title, Repo: x.Repo, Origin: x.Origin})
		}
	}
	if len(v.Queue.Rows) > 0 {
		r.Queue = make([]core.QueueItem, 0, len(v.Queue.Rows))
		for _, x := range v.Queue.Rows {
			r.Queue = append(r.Queue, core.QueueItem{ID: x.ID, Title: x.Title, Blocked: x.Blocked, Machine: x.Machine, Origin: x.Origin})
		}
	}
	if len(v.Snapshot.NeedsHuman) > 0 {
		r.Attention = make([]core.Attention, 0, len(v.Snapshot.NeedsHuman))
		for _, x := range v.Snapshot.NeedsHuman {
			r.Attention = append(r.Attention, core.Attention{Issue: x.Issue, Reason: x.Reason, Detail: x.Detail, Machine: x.Machine, Title: x.Title, Repo: x.Repo, Parts: x.Parts, Origin: x.Origin})
		}
	}
	if len(v.History.Runs) > 0 {
		r.History = make([]core.HistoryItem, 0, len(v.History.Runs))
		for _, x := range v.History.Runs {
			// A row from Lambe's projection (stopped, interrupted) carries its result as the phase, with no outcome.
			outcome := x.Outcome
			if outcome == "" {
				outcome = x.Phase
			}
			r.History = append(r.History, core.HistoryItem{Issue: x.Issue, Title: x.Title, Outcome: outcome, UpdatedAt: x.UpdatedAt})
		}
	}
	return r
}

// Domain and Guide make Lambe the Queues guider. With no config of its own anywhere (no
// explicit one, and `lambe doctor` reports its default config missing) it offers to write one.
// The doctor answer is cached briefly because Guide is asked on every redraw tick.
func (m *Module) Domain() core.DomainID { return core.DomainQueues }

// guideTTL is how long a "needs setup" answer is trusted before asking again (someone may run
// `lambe init` themselves), and how long to wait after a probe that gave no report. An answer of "nothing to set up" is kept until something changes
// (a setup step, or InvalidateGuide), so the tab is never probed again and again.
const guideTTL = 30 * time.Second

// InvalidateGuide forgets the cached setup answer; the next Guide asks lambe again.
func (m *Module) InvalidateGuide() {
	m.mu.Lock()
	m.guide, m.guideKnown = nil, false
	m.mu.Unlock()
}

func (m *Module) Guide(ctx context.Context) *core.Guide {
	if m.o.Demo || m.o.StateDir != "" { // a state dir chosen by the user means a setup of their own
		return nil
	}
	if cfg, _ := m.config(); cfg != "" {
		return nil
	}
	m.mu.Lock()
	if m.guideProbing || (m.guideKnown && (m.guide == nil && !m.guideUnsure || time.Since(m.guideAt) < guideTTL)) {
		g := m.guide
		m.mu.Unlock()
		return g
	}
	m.guideProbing = true
	bin := m.Bin()
	m.mu.Unlock()
	var g *core.Guide
	answered := false // only a report that was read says there is nothing to set up
	if out, _, err := m.o.Runner.Run(ctx, bin, "doctor", "-json"); err == nil {
		var checks []core.Check
		if json.Unmarshal(out, &checks) == nil && checks != nil {
			answered = true
			for _, c := range checks {
				if c.Name == "config" && c.Status == core.StatusFail {
					g = &queuesGuide
				}
			}
		}
	}
	m.mu.Lock()
	if !answered {
		g = m.guide
	}
	m.guide, m.guideAt, m.guideKnown, m.guideUnsure, m.guideProbing = g, time.Now(), true, !answered, false
	m.mu.Unlock()
	return g
}

var queuesGuide = core.Guide{Domain: core.DomainQueues, Step: core.StepQueues, Message: "Queues need a supervisor config", Action: "set up",
	Detail: "Writes an initial configuration for your fleet workspace. Nothing is started."}

// BuildInitArgv is the one argv the init write may run, for a config at configPath.
func (m *Module) BuildInitArgv(configPath string) ([]string, error) {
	if !filepath.IsAbs(configPath) || core.Sanitize(configPath) != configPath {
		return nil, errors.New("refused: the lambe config path must be absolute")
	}
	return []string{"lambe", "init", "-non-interactive", "-config", configPath}, nil
}

// RunInit runs `lambe init -non-interactive -config configPath` inside dir (the tracker
// directory; init writes a starter WORKFLOW.md and formula there, and the config to configPath),
// and then reads that config from now on. It never starts a daemon.
func (m *Module) RunInit(ctx context.Context, dir, configPath string) error {
	argv, err := m.BuildInitArgv(configPath)
	if err != nil {
		return err
	}
	m.mu.Lock()
	bin := m.Bin()
	m.mu.Unlock()
	if bin == "" {
		return errors.New("the built-in Queues is unavailable (see `abacus doctor`)")
	}
	if f := m.Located(); f.Src == core.SourcePATH && f.Ignored != "" {
		return fmt.Errorf("not writing: the Queues copy next to abacus was refused (%s); not setting up with a different one", f.Ignored)
	}
	if _, err := os.Stat(configPath); err == nil {
		return fmt.Errorf("refused: %s already exists", configPath)
	}
	run := core.Runner(core.ExecRunner{Dir: dir, Timeout: 30 * time.Second, Scrub: core.ScrubBeadsEnv})
	if m.o.InitRunner != nil {
		run = m.o.InitRunner(dir)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, exit, err := run.Run(ctx, bin, argv[1:]...)
	switch {
	case errors.Is(err, core.ErrTimedOut) || errors.Is(err, core.ErrCanceled):
		return core.UnknownOutcome("lambe init timed out; check " + configPath + " before retrying")
	case errors.Is(err, exec.ErrWaitDelay): // it exited 0
		return core.UnknownOutcome("lambe init finished but did not close its output; check " + configPath + " before retrying")
	case err != nil:
		return fmt.Errorf("Queues setup could not run: %s", core.Sanitize(err.Error()))
	case exit < 0: // killed by a signal: it may have written some of its files first
		return core.UnknownOutcome("lambe init was stopped before it finished; check " + configPath + " and " + dir + " before retrying")
	}
	_, statErr := os.Stat(configPath)
	switch {
	case exit != 0 && statErr == nil:
		return core.UnknownOutcome(fmt.Sprintf("lambe init exited %d but left a config at %s; check it before retrying", exit, configPath))
	case exit != 0:
		return fmt.Errorf("Queues setup exited %d and wrote no config", exit)
	case statErr != nil: // it says it worked, so its other files may be there
		return core.UnknownOutcome("lambe init finished but there is no config at " + configPath + "; check " + dir + " before retrying")
	}
	m.SetConfigPath(configPath)
	return nil
}

// NoDaemonReason is the plain wording for "nothing is supervising": the queue is empty because
// no supervisor is running, not because anything is broken.
const NoDaemonReason = "The supervisor is not running, so there are no live runs or queue to show."

// StartHint says how to start the supervisor. abacus never does it for you.
func (m *Module) StartHint() string {
	if cfg, _ := m.config(); cfg != "" {
		return "Start it yourself with: lambe run -config " + cfg + "  (abacus never starts it for you). Its state API must be on to show live runs."
	}
	return "Start it yourself with: lambe run  (abacus never starts it for you). Its state API must be on to show live runs."
}

// RunState is the run's state as the typed core value, read once here so no front end matches strings.
func (r Run) RunState() core.RunState { return core.ParseRunState(r.State) }

// GlobalQueues lists every Queues daemon of this machine with the project it belongs to, from
// `lambe global --json` (lambe 0.15 adds project_dir and config_path; older ones lack the command or the
// fields, and the error or empty fields then mean "no project known"). Read only.
func (m *Module) GlobalQueues(ctx context.Context) ([]core.GlobalQueue, error) {
	if m.o.Demo || m.Bin() == "" {
		return nil, nil
	}
	out, exit, err := m.o.Runner.Run(ctx, m.Bin(), "global", "--json", "--state-dir", m.stateDir(ctx))
	if err != nil || exit != 0 {
		return nil, fmt.Errorf("lambe global --json failed")
	}
	var raw []struct {
		Instance   string            `json:"instance"`
		Machine    string            `json:"machine"`
		ConfigPath string            `json:"config_path"`
		ProjectDir string            `json:"project_dir"`
		Rows       []json.RawMessage `json:"rows"`
		Error      string            `json:"error"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("lambe global --json: %w", err)
	}
	qs := make([]core.GlobalQueue, 0, len(raw))
	failed := ""
	for _, r := range raw {
		if r.Error != "" { // lambe could not read this queue: its empty rows are not "0 queued"
			if failed == "" {
				failed = r.Error
			}
			continue
		}
		qs = append(qs, core.GlobalQueue{Instance: r.Instance, Machine: r.Machine, ConfigPath: r.ConfigPath, ProjectDir: r.ProjectDir, Queued: len(r.Rows)})
	}
	if failed != "" && len(qs) == 0 {
		return nil, fmt.Errorf("lambe global --json: %s", core.Sanitize(failed))
	}
	return qs, nil
}
