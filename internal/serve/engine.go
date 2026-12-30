package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/query"
	"github.com/andrew-bierman/abacus/internal/taskview"
)

// topics are what subscribe accepts.
var topics = []string{"tasks", "workspace", "agents"}

// Engine is the domain side of the server: it reads through core's providers and plans writes through
// core's gate. It holds no logic of its own that the CLI and the TUI do not also have, only the glue.
type Engine struct {
	cfg    Config
	notify func(core.ServeNotice) bool
	plans  *planStore
	since  sinceStore
	snaps  core.MemorySnapshotStore // each workspace's last snapshot, so a refresh reads only what changed
	memo   snapMemo                 // the last whole read per scope, for a request that accepts max_age_ms
	// reading is how far the all-projects read in flight has got, nil when none is: a first-paint answer carries
	// it, so a client can say "reading 37 of 94 projects" while it shows what was read so far.
	reading atomic.Pointer[core.ReadingProgress]

	emu    sync.Mutex
	reg    *core.Registry
	detect *core.DetectRun          // the detection in flight, or the last one (reused for EntryTTL); nil after a write
	owed   map[*core.DetectRun]bool // detections a request was given in part: "engine" is notified when they end

	pmu   sync.Mutex // the detection of each project a qualified id was routed to, kept for EntryTTL (route.go)
	projs map[string]*core.DetectRun

	dmu    sync.Mutex // the last project scan, reused for EntryTTL: walking the folders costs about a second
	disc   core.ProjectDiscovery
	discAt time.Time
	discK  string

	prepStarted atomic.Bool // unpacking of the built-in tools was started (once)
	prepDone    atomic.Bool
	told        atomic.Bool // a request was answered "preparing"
	prepCh      chan struct{}

	writeMu   chan struct{} // one write at a time: the client's applies are serialized here
	macClient atomic.Bool   // the handshake named the native app, so its writes are audited via "mac"
	macVer    atomic.Value  // the version that app said it is (a string), for the doctor's app-and-engine check
	closing   atomic.Bool   // the server is shutting down: no apply that has not started may start

	// readTasks and readAgents: the client has asked for them, so a watcher baseline taken later may be newer
	// than what it was given (see watchTasks).
	readTasks, readAgents atomic.Bool

	amu     sync.Mutex // the agents scan: one in flight, the last answer kept for AgentsTTL (agentsReport)
	aflight *agentsFlight
	arep    core.AgentsReport
	aat     time.Time

	root context.Context
	wmu  sync.Mutex
	subs map[string]*watch

	tasks  atomic.Int64 // how many tasks the last whole read of the engine's own tracker held (see watchTasks)
	unread unreadSet    // the projects the last merged read could not read (see watchTasks)

	bg sync.WaitGroup // the watchers and scans that outlive the request that started them
}

// background runs f apart from the request that started it. settle waits for it.
func (e *Engine) background(f func()) {
	e.bg.Add(1)
	go func() {
		defer e.bg.Done()
		f()
	}()
}

// settle waits, once lifetime is over and no request runs, until what runs in the background has stopped, at most
// for atMost. A process that exited before would leave the tool a watcher was running behind: it is this process that
// kills it.
func (e *Engine) settle(atMost time.Duration) {
	done := make(chan struct{})
	go func() { e.bg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(atMost):
	}
}

func newEngine(cfg Config, notify func(core.ServeNotice) bool) *Engine {
	return &Engine{cfg: cfg, notify: notify, plans: newPlanStore(cfg.Limits.MaxPlans, cfg.PlanTTL, cfg.Now),
		prepCh: make(chan struct{}), writeMu: make(chan struct{}, 1), subs: map[string]*watch{}}
}

// attach gives the engine the server's lifetime: its watchers end with it.
func (e *Engine) attach(root context.Context) { e.root = root }

// prepGrace is how long a request waits for the built-in tools to be unpacked before it is told
// "preparing" instead (a var so tests can shorten it).
var prepGrace = 300 * time.Millisecond

// entries detects the providers, reusing the answer for EntryTTL (a refresh the TUI would do on r).
// Unpacking the built-in tools (a first run) happens in the background without holding emu, so other
// requests are never queued behind it: while it runs the answer is a typed "preparing" for every
// provider, and a notification on topic "engine" says when it is done. need names the domains the request cannot
// do without: their tools are waited for (see detected).
func (e *Engine) entries(ctx context.Context, need ...core.DomainID) []core.Entry {
	e.emu.Lock()
	if e.reg == nil {
		e.reg = e.cfg.Build()
	}
	reg := e.reg
	e.emu.Unlock()
	if !e.prepared(ctx, reg) {
		return reg.PreparingEntries("Preparing the built-in tools (first run only); this refreshes by itself.")
	}
	e.emu.Lock()
	run := e.detect
	if run == nil || !run.Fresh(e.cfg.EntryTTL) {
		run = reg.StartDetect(e.lifetime())
		e.detect = run
	}
	e.emu.Unlock()
	return e.detected(ctx, run, need...)
}

// detectGrace is how long after a detection began its requests wait for every tool. It is past the first
// attempt of each (core.DetectDeadline) and well inside a request's own deadline, so one hung tool, which is
// tried again for much longer, costs its own domain and never the whole request (a var so tests can shorten it).
var detectGrace = core.DetectDeadline + 2*time.Second

// setupNeeds are the domains a setup step is planned from: with one of their tools silent, the state would be guessed.
var setupNeeds = []core.DomainID{core.DomainTasks, core.DomainLeases, core.DomainQueues}

// detected is run's answer for one request: every tool, or after detectGrace the ones that have answered, with
// the others as "preparing"; the tools of the domains in need are waited for as long as the request lasts. A client given a partial answer is told on topic "engine" when the rest are in.
func (e *Engine) detected(ctx context.Context, run *core.DetectRun, need ...core.DomainID) []core.Entry {
	en, complete := run.Wait(ctx, detectGrace, need...)
	if !complete && ctx.Err() == nil {
		e.emu.Lock()
		first := !e.owed[run]
		if e.owed == nil {
			e.owed = map[*core.DetectRun]bool{}
		}
		e.owed[run] = true
		e.emu.Unlock()
		if first {
			go func() {
				<-run.Done()
				e.emu.Lock()
				delete(e.owed, run)
				e.emu.Unlock()
				e.tell(e.lifetime(), core.ServeNotice{Topic: "engine", Reason: toolsReady + ": every tool has been checked"})
			}()
		}
	}
	return en
}

// toolsReady starts the reason of every "engine" notice that is good news: the Mac app reads again on it and
// shows no warning (AppModel.toolsReady).
const toolsReady = "the built-in tools are ready"

// lifetime is the context of work that outlives the request that started it: the server's own.
func (e *Engine) lifetime() context.Context {
	if e.root == nil {
		return context.Background()
	}
	return e.root
}

// prepared reports whether the built-in tools are unpacked, starting that in the background once and
// giving it prepGrace to finish (the usual case, tools already there, is instant).
func (e *Engine) prepared(ctx context.Context, reg *core.Registry) bool {
	if e.prepDone.Load() {
		return true
	}
	if e.prepStarted.CompareAndSwap(false, true) {
		root := e.lifetime()
		go func() {
			_ = core.Recovered(func() { reg.Prepare(root, false) }) // detection then says what is wrong with each tool
			// Before anyone is let through: after it, a read they began would not be kept.
			e.invalidate()
			e.prepDone.Store(true)
			close(e.prepCh)
			if e.told.Load() { // only a request that was told "preparing" needs to hear it is over
				e.tell(root, core.ServeNotice{Topic: "engine", Reason: toolsReady})
			}
		}()
	}
	select {
	case <-e.prepCh:
		return true
	case <-time.After(prepGrace):
	case <-ctx.Done():
	}
	e.told.Store(true)
	return e.prepDone.Load() // finished in the same moment: the answer can be real after all
}

func (e *Engine) invalidate() {
	e.emu.Lock()
	e.detect = nil
	e.pmu.Lock()
	e.projs = nil
	e.pmu.Unlock()
	e.emu.Unlock()
	e.memo.clear()
}

// errDemoApply is the refusal of a write in demo mode.
func errDemoApply(what string) error {
	return failErr(core.CodeRefused, "%s: demo data cannot be changed (nothing was written)", what)
}

// demoAudit is the backstop behind the demo refusal of apply: in demo mode an audit record cannot be written,
// so a write that slipped past the guard is stopped by the gate (fail closed) before it runs. It is not a
// reader, so a board plan made in demo mode never reads the real audit log for a repeat.
type demoAudit struct{}

func (demoAudit) Record(core.AuditEntry) error {
	return errors.New("demo mode: nothing can be written")
}

func (e *Engine) audit() core.Audit {
	if e.cfg.Demo {
		return demoAudit{}
	}
	via := core.ViaServe
	if e.macClient.Load() {
		via = core.ViaMac
	}
	if e.cfg.Audit != nil {
		return core.WithVia(e.cfg.Audit, via)
	}
	return core.WithVia(core.DefaultAudit(), via)
}

// decodeParams reads the params object strictly: an unknown field is an error, not ignored.
func decodeParams(raw json.RawMessage, v any) error {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return usageErr("invalid params: %s", core.Sanitize(err.Error()))
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return usageErr("invalid params: trailing data")
	}
	return nil
}

func (e *Engine) methods() map[string]method {
	m := map[string]method{
		"version":       {fn: e.report("version"), domain: "meta"},
		"doctor":        {fn: e.report("doctor"), domain: "meta"},
		"status":        {fn: e.report("status"), domain: "meta"},
		"board":         {fn: e.domain(core.DomainBoard), domain: "board"},
		"leases":        {fn: e.domain(core.DomainLeases), domain: "leases"},
		"queues":        {fn: e.domain(core.DomainQueues), domain: "queues"},
		"tasks.summary": {fn: e.domain(core.DomainTasks), domain: "tasks"},
		"agents":        {fn: e.agents, domain: "agents"},
		"search":        {fn: e.search, domain: "search"},
		"tasks.list":    {fn: e.tasksList(false), domain: "tasks"},
		"tasks.tree":    {fn: e.tasksList(true), domain: "tasks"},
		"tasks.board":   {fn: e.tasksBoard, domain: "tasks"},
		"tasks.since":   {fn: e.tasksSince, domain: "tasks"},
		"tasks.show":    {fn: e.tasksShow, domain: "tasks"},
		"tasks.graph":   {fn: e.tasksGraph, domain: "tasks"},
		"tasks.history": {fn: e.tasksHistory, domain: "tasks"},
		"workspace":     {fn: e.workspace, domain: "workspace"},
		"workspaces":    {fn: e.workspaces, domain: "tasks"},
		"setup.state":   {fn: e.setupState, domain: "setup"},
		"config.show":   {fn: e.configShow, domain: "config"},

		"subscribe":   {fn: e.subscribe(true)},
		"unsubscribe": {fn: e.subscribe(false)},

		"plan.tasks.bulk":  {fn: e.planBulk},
		"plan.board.post":  {fn: e.planBoard(core.BoardPost)},
		"plan.board.reply": {fn: e.planBoard(core.BoardReply)},
		"plan.setup":       {fn: e.planSetup},
		"plan.queue.add":   {fn: e.planQueue(core.ActionAdd)},
		"plan.queue.retry": {fn: e.planQueue(core.ActionRetry)},
		"plan.queue.stop":  {fn: e.planQueue(core.ActionStop)},
		"plan.config.set":  {fn: e.planConfigSet},
		"plan.cancel":      {fn: e.planCancel},
		"apply":            {fn: e.apply, write: true, deadline: core.BulkTotalTimeout + 30*time.Second},
	}
	for op := range taskFields {
		m["plan.task."+string(op)] = method{fn: e.planTask(op)}
	}
	if e.cfg.Demo {
		// Demo data cannot be changed: apply is always refused. Every plan is made against the demo data (the
		// setup steps and the settings too), flagged "demo": true with a demo-marked digest, so a client can show
		// its confirm sheets; nothing it holds can be applied.
		md := m["apply"]
		md.fn = func(context.Context, json.RawMessage) (any, error) { return nil, errDemoApply("apply") }
		m["apply"] = md
	}
	return m
}

// ---- reads ----

func (e *Engine) report(kind string) handler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		if err := decodeParams(raw, &struct{}{}); err != nil {
			return nil, err
		}
		en := e.entries(ctx)
		switch kind {
		case "version":
			return core.VersionReport(e.cfg.Version, en), nil
		case "doctor":
			r := core.DoctorReport(ctx, e.cfg.Version, en)
			if v, _ := e.macVer.Load().(string); e.macClient.Load() {
				if m, ok := core.AppEngineModule(v, e.cfg.Version); ok {
					r.Modules = append(r.Modules, m)
				}
			}
			return r, nil
		}
		return core.FleetStatusReport(ctx, e.cfg.Version, en), nil
	}
}

func (e *Engine) domain(id core.DomainID) handler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		if err := decodeParams(raw, &struct{}{}); err != nil {
			return nil, err
		}
		d := core.ReadDomain(ctx, e.entries(ctx, id), id)
		switch id {
		case core.DomainBoard:
			return d.Board, nil
		case core.DomainLeases:
			return d.Leases, nil
		case core.DomainQueues:
			return d.Queues, nil
		}
		return d.Tasks, nil
	}
}

func (e *Engine) agents(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		Harness string `json:"harness"`
		State   string `json:"state"`
		Repo    string `json:"repo"`
		Query   string `json:"query"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	f := core.AgentFilter{Harness: p.Harness, Repo: p.Repo, Query: p.Query}
	if p.State != "" {
		f.State = core.AgentState(strings.ToLower(p.State))
		if !f.State.Valid() {
			return nil, usageErr("unknown state %q", core.Sanitize(p.State))
		}
	}
	r, err := e.agentsReport(ctx)
	if err != nil {
		return nil, err
	}
	return r.Filtered(f), nil
}

type agentsFlight struct {
	done chan struct{}
	rep  core.AgentsReport
	err  error // the scan failed unexpectedly (core.ErrProviderPanic)
}

// agentsReport is the one scan of the agents for the watcher and every request. A scan reads the processes, the
// session files and git, a second or more on a machine with many agents, and the requests of one screen arrive
// together (the watcher's first look, a window, a live refetch, a second window) and are served one at a time:
// each used to run its own scan after the one before it. Now a request that arrives during a scan waits for that
// one, and one that arrives within AgentsTTL of the last gets its answer. The scan runs on the server's own
// context, so a request that gives up does not cancel the others'. The caller must not change the report.
func (e *Engine) agentsReport(ctx context.Context) (core.AgentsReport, error) {
	e.amu.Lock()
	if ttl := e.cfg.AgentsTTL; ttl > 0 && !e.aat.IsZero() && youngerThan(e.aat, ttl) {
		r := e.arep
		e.amu.Unlock()
		return r, nil
	}
	f := e.aflight
	if f == nil {
		f = &agentsFlight{done: make(chan struct{})}
		e.aflight = f
		root := e.lifetime()
		e.background(func() {
			rctx, cancel := context.WithTimeout(root, 30*time.Second)
			defer cancel()
			var rep core.AgentsReport
			preparing := false
			perr := core.Recovered(func() {
				en := e.entries(rctx, core.DomainAgents)
				preparing = core.PreparingFor(en, core.DomainAgents)
				rep = core.ReadDomain(rctx, en, core.DomainAgents).Agents
			})
			e.amu.Lock()
			f.rep, f.err, e.aflight = rep, perr, nil
			if rctx.Err() == nil && perr == nil && !preparing { // a scan cut short, one that failed, or one made before its tools were ready is not remembered
				e.arep, e.aat = rep, wallNow()
			}
			e.amu.Unlock()
			close(f.done)
		})
	}
	e.amu.Unlock()
	select {
	case <-f.done:
		return f.rep, f.err
	case <-ctx.Done():
		return core.AgentsReport{}, ctx.Err()
	}
}

func (e *Engine) search(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		Query   string   `json:"query"`
		Domains []string `json:"domains"`
		Limit   int      `json:"limit"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	text := strings.TrimSpace(p.Query)
	if text == "" {
		return nil, usageErr("search needs a query")
	}
	if p.Limit == 0 {
		p.Limit = core.DefaultSearchLimit
	}
	if p.Limit < 1 || p.Limit > core.MaxSearchLimit {
		return nil, usageErr("limit is 1 to %d", core.MaxSearchLimit)
	}
	if utf8.RuneCountInString(text) > query.MaxLen {
		return nil, usageErr("bad query: longer than %d characters", query.MaxLen)
	}
	if _, err := query.Parse(text); err != nil {
		return nil, usageErr("bad query: %v", err)
	}
	var doms []core.DomainID
	for _, d := range p.Domains {
		id := core.DomainID(strings.ToLower(strings.TrimSpace(d)))
		if !slices.Contains(core.SearchOrder, id) {
			return nil, usageErr("unknown domain %q (tasks, board, leases, queues, agents)", core.Sanitize(d))
		}
		doms = append(doms, id)
	}
	now := e.cfg.Now()
	feeds := taskview.SearchReaders{
		Tasks: func(ctx context.Context, src core.TaskSource) (core.SearchFeed, error) {
			snap, _, err := e.readTracker(ctx, src)
			if err != nil {
				return core.SearchFeed{}, err
			}
			return e.memo.search("this", snap).at(snap, now), nil
		},
		Agents: e.agentsReport,
	}.Read(ctx, e.entries(ctx), now, doms)
	rep, err := core.NewSearchIndex(feeds...).Search(text, core.SearchOptions{Now: now, Limit: p.Limit, Domains: doms})
	if err != nil {
		return nil, usageErr("bad query: %v", err)
	}
	for _, s := range rep.Domains {
		if s.Searched() {
			return rep, nil
		}
	}
	return nil, failErr(core.CodeNotConnected, "no domain could be searched")
}

// snapshot reads the whole tracker, as the list reads it.
func (e *Engine) snapshot(ctx context.Context) (core.TaskSnapshot, core.Providers, error) {
	pr := core.ResolveProviders(e.entries(ctx, core.DomainTasks))
	if pr.Source == nil {
		return core.TaskSnapshot{}, pr, failErr(core.CodeNotConnected, "tasks: not connected. %s", core.HowToConnectFor(core.DomainTasks))
	}
	snap, _, err := e.readTracker(ctx, pr.Source)
	if err != nil {
		return snap, pr, fromErr(err)
	}
	return snap, pr, nil
}

// readTracker is the tracker whole, for every request and the watcher. Reading one runs the tracker's own tool and
// decodes its export, a second or more for a big one, and most reads find what the last one did: a detail opened from
// a list, a refresh on a timer, the refetch after a notice whose watcher has just read. So when the source can prove
// that nothing was written since the kept read (core.ExactFingerprinter), that read is the answer, and from then on
// counts as begun now. The proof is taken after the call began, so the answer is as fresh as a read would be.
//
// What is read is kept for the next one, under the proof only when that did not move meanwhile.
func (e *Engine) readTracker(ctx context.Context, src core.TaskSource) (core.TaskSnapshot, readMark, error) {
	mark := e.memo.begin()
	proof := e.exactFingerprint(ctx, src)
	if snap, ok := e.memo.renew("this", proof, mark); ok {
		return snap, mark, nil
	}
	snap, err := src.Snapshot(ctx)
	if err != nil || ctx.Err() != nil { // a merged read cut off part way is no error, but it is not whole
		return snap, mark, err
	}
	if len(snap.Unread) > 0 || (proof != "" && e.exactFingerprint(ctx, src) != proof) {
		proof = "" // incomplete, or written to while it was read
	}
	e.memo.putProven("this", snap, mark, proof)
	e.tasks.Store(int64(len(snap.Issues)))
	return snap, mark, nil
}

// exactFingerprint is src's proof of what it holds now, "" when it has none.
func (e *Engine) exactFingerprint(ctx context.Context, src core.TaskSource) string {
	f, ok := src.(core.ExactFingerprinter)
	if !ok {
		return ""
	}
	cctx, cancel := context.WithTimeout(ctx, e.cfg.PollSlow)
	defer cancel()
	fp, err := f.ExactFingerprint(cctx)
	if err != nil {
		return ""
	}
	return fp
}

// scopeAll reads the scope parameter of the task reads: "" and "this" mean the one tracker, "all" every
// workspace under the roots (read only).
func scopeAll(scope string) (bool, error) {
	switch scope {
	case "", "this":
		return false, nil
	case "all":
		return true, nil
	}
	return false, usageErr("unknown scope %q (this, all)", core.Sanitize(scope))
}

// globalRead scans the configured roots and reads every workspace found; one that cannot be read is
// reported in its row, not fatal. The settings file is not read in demo mode.
func (e *Engine) globalRead(ctx context.Context, suggest bool) (core.ProjectDiscovery, []core.ProjectRead, core.TaskSnapshot, error) {
	ps := core.ResolveProviders(e.entries(ctx, core.DomainTasks)).Projects
	if ps == nil {
		return core.ProjectDiscovery{}, nil, core.TaskSnapshot{}, failErr(core.CodeNotConnected, "workspaces: not connected. %s", core.HowToConnectFor(core.DomainTasks))
	}
	disc, err := e.scan(ps, suggest)
	if err != nil {
		return core.ProjectDiscovery{}, nil, core.TaskSnapshot{}, err
	}
	e.reading.Store(&core.ReadingProgress{Total: len(disc.Projects)})
	defer e.reading.Store(nil)
	reads := core.ReadProjectsCached(ctx, disc.Projects, ps.SourceFor, core.NewLayeredStore(slimMemory{&e.snaps}, core.SlimReads(e.diskStore())),
		func(done, total int) { e.reading.Store(&core.ReadingProgress{Done: done, Total: total}) })
	for i := range reads { // one just read from its tracker is whole: nothing here shows the text, so none is kept
		reads[i].Snapshot = reads[i].Snapshot.Slim()
	}
	dirs := make([]string, len(disc.Projects))
	for i, p := range disc.Projects {
		dirs[i] = p.Dir
	}
	e.snaps.Retain(dirs)
	snap := core.MergeProjects(reads)
	if snap.ReadAt.IsZero() {
		snap.ReadAt = e.cfg.Now()
	}
	return disc, reads, snap, nil
}

// slimMemory keeps each workspace's snapshot without its free text. The engine's all-projects reads feed lists, trees
// and boards only, and the text was most of what the memory held (docs/design/2026-12-09-lazy-task-text.md); the
// disk copy, which the command line shares, keeps the whole.
type slimMemory struct{ *core.MemorySnapshotStore }

func (m slimMemory) Save(dir, fp string, snap core.TaskSnapshot) {
	m.MemorySnapshotStore.Save(dir, fp, snap.Slim())
}

func (e *Engine) diskStore() core.SnapshotStore {
	if e.cfg.Demo {
		return nil
	}
	return core.RetrySoon(core.DefaultSnapshotStore(e.cfg.Version, os.Getenv))
}

// discover is the project scan, reused for EntryTTL while the roots are the same (a project added meanwhile
// shows after that, as a provider change does).
func (e *Engine) discover(ps core.ProjectSource, roots, extra []string) core.ProjectDiscovery {
	k := strings.Join(roots, "\x00") + "\x01" + strings.Join(extra, "\x00")
	e.dmu.Lock()
	defer e.dmu.Unlock()
	if e.discK == k && !e.discAt.IsZero() && e.cfg.Now().Sub(e.discAt) < e.cfg.EntryTTL {
		return e.disc
	}
	d := ps.DiscoverProjects(roots, extra)
	e.disc, e.discAt, e.discK = d, e.cfg.Now(), k
	return d
}

// lastGood is what a client may paint first: the last kept read of every workspace, no process run. ok is
// false in demo data (there is nothing real to keep) and when nothing has been kept yet.
func (e *Engine) lastGood() (core.TaskSnapshot, bool) {
	if e.cfg.Demo {
		return core.TaskSnapshot{}, false
	}
	snap, ok := core.LastGood(&e.snaps, core.SlimReads(e.diskStore()), e.stillWanted())
	if ok && snap.ReadAt.IsZero() {
		snap.ReadAt = e.cfg.Now()
	}
	return snap.Slim(), ok
}

// stillWanted reports whether a kept workspace is still to be shown: its tracker is there and no exclude rule
// names it. Both are cheap, so a first paint does not wait for a scan.
func (e *Engine) stillWanted() func(string) bool {
	var rules core.ScanRules
	st := e.cfg.Config
	if st.Path == "" {
		st.Path, _ = core.DefaultConfigPath()
	}
	cwd, _ := os.Getwd()
	if eff, err := core.LoadEffective(st, cwd); err == nil {
		rules = eff.Config.ScanRules()
	}
	compiled := rules.Compile()
	return func(dir string) bool {
		_, err := os.Stat(filepath.Join(dir, ".beads"))
		return err == nil && !compiled.Excluded(dir)
	}
}

// workspaces is the table of contents of the global view: each workspace found with its counts.
func (e *Engine) workspaces(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		Suggest bool `json:"suggest"` // with no roots set, look in the usual project folders (read only, nothing saved)
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	disc, reads, snap, err := e.globalRead(ctx, p.Suggest)
	if err != nil {
		return nil, err
	}
	return taskview.WorkspacesReport(disc, reads, snap, e.cfg.Now(), e.cfg.Demo), nil
}

// maxAgeCap bounds max_age_ms: a client cannot make the engine serve data older than this.
const maxAgeCap = 60 * time.Second

// taskSnapshot is the snapshot a task read works on: the one tracker, or every workspace. A request that
// names max_age_ms accepts the last whole read of that scope when it is at most that old (a filter, a sort
// or a section switch changes the view, not the tracker); the default is a fresh read, as always. A write
// drops what is kept, and every whole read (the watcher's included) renews it. Fresh means begun after the
// request arrived: the requests of one screen wait for each other's read, and one read that began after they
// all arrived answers them all.
func (e *Engine) taskSnapshot(ctx context.Context, scope string, maxAgeMS int, cached bool) (core.TaskSnapshot, error) {
	all, err := scopeAll(scope)
	if err != nil {
		return core.TaskSnapshot{}, err
	}
	key := "this"
	if all {
		key = "all"
		if cached { // a first paint: the last kept read, answered at once; the client reads again for the real one
			snap, ok := e.lastGood()
			if !ok {
				return core.TaskSnapshot{}, failErr(core.CodeNotFound, "nothing has been read yet (the client reads again without cached)")
			}
			return snap, nil
		}
	}
	if maxAgeMS < 0 {
		return core.TaskSnapshot{}, usageErr("max_age_ms is at least 0")
	}
	// Capped in milliseconds, before it is multiplied: a max_age_ms too large for a duration would wrap into a
	// negative one, which is no age at all, and the request asking for the oldest data would read afresh.
	maxAge := time.Duration(maxAgeCap)
	if ms := int64(maxAgeMS); ms < int64(maxAgeCap/time.Millisecond) {
		maxAge = time.Duration(ms) * time.Millisecond
	}
	if s, ok := e.memo.get(key, maxAge, arrival(ctx)); ok {
		return s, nil
	}
	e.entries(ctx, core.DomainTasks) // the first request prepares the tools, which clears the memo: not during its read
	var snap core.TaskSnapshot
	if all {
		mark := e.memo.begin()
		_, _, snap, err = e.globalRead(ctx, false)
		if err == nil && ctx.Err() == nil { // a merged read cut off part way is no error, but it is not whole
			e.memo.put(key, snap, mark)
		}
	} else {
		snap, _, err = e.snapshot(ctx) // keeps it
	}
	if err == nil && ctx.Err() == nil {
		e.unread.set(snap.Unread)
	}
	return snap, err
}

type arrivalKey struct{}

// withArrival notes when a request was received, before it waited for a slot or for another read.
func withArrival(ctx context.Context, at time.Time) context.Context {
	return context.WithValue(ctx, arrivalKey{}, at)
}

func arrival(ctx context.Context) time.Time {
	at, _ := ctx.Value(arrivalKey{}).(time.Time)
	return at
}

// snapMemo is the last whole read of each scope and when it began: what was written after that may be missing
// from it, however long it took. gen counts the clears (one per write): a read that began before a clear may hold
// what the tracker was before that write, so it is not kept. A snapshot no request could accept any more (older
// than maxAgeCap) is let go, so an idle server does not hold a big tracker.
type snapMemo struct {
	mu  sync.Mutex
	by  map[string]memoSnap
	gen uint64
}

type memoSnap struct {
	snap  core.TaskSnapshot
	proof string // what the tracker proved it held at that read (core.ExactFingerprinter); "" when it cannot
	readMark
	drop *time.Timer
	docs *searchDocs // what search made of snap; it goes when snap does
}

// searchDocs is a kept read as the documents search scans. Making them (every row derived, every text lower-cased)
// costs many times the scan, and a search field asks at each pause in typing.
type searchDocs struct {
	mu          sync.Mutex // held while they are made, so searches that arrive together make them once
	feed        core.SearchFeed
	made, until time.Time // they hold from made until the clock alone changes one (zero: it never does)
}

// at is snap as a feed at now.
func (d *searchDocs) at(snap core.TaskSnapshot, now time.Time) core.SearchFeed {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.made.IsZero() || now.Before(d.made) || (!d.until.IsZero() && !now.Before(d.until)) {
		v := taskview.Build(snap, now)
		feed := core.SearchFeed{Domain: core.DomainTasks, Docs: v.SearchDocs()}
		until := v.NextWake() // a deferral ends: a task becomes ready
		if stale := feed.NextStale(); until.IsZero() || (!stale.IsZero() && stale.Before(until)) {
			until = stale
		}
		d.feed, d.made, d.until = feed.Prepare(), now, until
	}
	f := d.feed
	f.ReadAt = now
	return f
}

// wallNow is the time a kept read is stamped with: by the wall clock, since the monotonic one stops while the machine
// sleeps and a read from before that would pass as seconds old.
func wallNow() time.Time { return time.Now().Round(0) }

// youngerThan reports whether a read stamped at is at most maxAge old. One from the future (the clock was set back)
// has no known age, so it is not.
func youngerThan(at time.Time, maxAge time.Duration) bool {
	age := time.Since(at)
	return age >= 0 && age <= maxAge
}

// readMark is taken before a read begins and handed to put with what was read.
type readMark struct {
	gen   uint64
	began time.Time // orders reads and requests
	wall  time.Time // began by the wall clock alone, for the age: the monotonic one stops while the machine sleeps
}

// get is the kept read of key when it is at most maxAge old, or began after the request arrived (zero: unknown).
func (m *snapMemo) get(key string, maxAge time.Duration, arrived time.Time) (core.TaskSnapshot, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.by[key]
	if !ok {
		return core.TaskSnapshot{}, false
	}
	if (maxAge > 0 && youngerThan(e.wall, maxAge)) || (!arrived.IsZero() && e.began.After(arrived)) {
		return e.snap, true
	}
	return core.TaskSnapshot{}, false
}

// search is where the documents made of snap are kept: with the read of key when that is still snap, else with nothing,
// for this one search.
func (m *snapMemo) search(key string, snap core.TaskSnapshot) *searchDocs {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.by[key]; ok && len(snap.Issues) > 0 && len(e.snap.Issues) == len(snap.Issues) && &e.snap.Issues[0] == &snap.Issues[0] {
		return e.docs
	}
	return &searchDocs{}
}

func (m *snapMemo) begin() readMark {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	return readMark{gen: m.gen, began: now, wall: now.Round(0)}
}

// put keeps a whole read, unless the memo was cleared since it began (the read spans a write) or a read that began
// later is already kept (the watcher and a request read side by side, and the older may end last).
func (m *snapMemo) put(key string, s core.TaskSnapshot, mark readMark) {
	m.putProven(key, s, mark, "")
}

// putProven is put for a read that the tracker proved to be what it held at mark (see renew).
func (m *snapMemo) putProven(key string, s core.TaskSnapshot, mark readMark, proof string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if mark.gen == m.gen {
		m.keep(key, s, mark, proof, &searchDocs{})
	}
}

// renew is the kept read of key when proof, taken after mark, is the one it was read at. It is then kept as a read of
// mark: the tracker held just that when mark was taken.
func (m *snapMemo) renew(key, proof string, mark readMark) (core.TaskSnapshot, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.by[key]
	if !ok || proof == "" || e.proof != proof || mark.gen != m.gen {
		return core.TaskSnapshot{}, false
	}
	m.keep(key, e.snap, mark, proof, e.docs)
	return e.snap, true
}

// keep is putProven for a caller that holds mu and has checked the generation.
func (m *snapMemo) keep(key string, s core.TaskSnapshot, mark readMark, proof string, docs *searchDocs) {
	old, had := m.by[key]
	if had && old.began.After(mark.began) {
		return
	}
	if had {
		old.drop.Stop()
	}
	if m.by == nil {
		m.by = map[string]memoSnap{}
	}
	m.by[key] = memoSnap{s, proof, mark, time.AfterFunc(maxAgeCap-time.Since(mark.began), func() { m.expire(key, mark) }), docs}
}

// expire lets go of the read kept under key if it is still the one of mark.
func (m *snapMemo) expire(key string, mark readMark) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.by[key]; ok && e.readMark == mark {
		delete(m.by, key)
	}
}

func (m *snapMemo) clear() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dropBefore(time.Time{}, true)
}

// changedBy drops what was read before the read of mark, which found a change. When a write cleared the memo since
// that read began, there is nothing older left, and that read itself is out of date.
func (m *snapMemo) changedBy(mark readMark) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if mark.gen == m.gen {
		m.dropBefore(mark.began, false)
	}
}

// dropBefore lets go of every kept read, or of those that began before at, and has no read now in flight kept.
// Callers hold mu.
func (m *snapMemo) dropBefore(at time.Time, all bool) {
	for k, e := range m.by {
		if all || e.began.Before(at) {
			e.drop.Stop()
			delete(m.by, k)
		}
	}
	m.gen++
}

type listParams struct {
	Cached  bool   `json:"cached"` // all workspaces only: answer from what was last read, with no read of the trackers
	Scope   string `json:"scope"`
	Query   string `json:"query"`
	Sort    string `json:"sort"`
	Reverse bool   `json:"reverse"`
	Preset  string `json:"preset"`
	// MaxAgeMS accepts a read of the tracker at most this old (0, the default, reads fresh). Limit and Offset
	// window the rows of tasks.list (Limit 0 is every row); matched and total always count the whole list.
	MaxAgeMS int `json:"max_age_ms"`
	Limit    int `json:"limit"`
	Offset   int `json:"offset"`
}

func (e *Engine) tasksList(tree bool) handler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var p listParams
		if err := decodeParams(raw, &p); err != nil {
			return nil, err
		}
		pq, err := query.Parse(p.Query)
		if err != nil {
			return nil, usageErr("bad query: %v", err)
		}
		opts := taskview.ListOptions{Query: pq, Sort: taskview.DefaultSort()}
		if p.Sort != "" {
			k := taskview.SortKey(strings.ToLower(p.Sort))
			if !k.Valid() {
				return nil, usageErr("unknown sort %q", core.Sanitize(p.Sort))
			}
			opts.Sort = taskview.Sort{Key: k, Desc: k.DefaultDesc()}
		}
		if p.Reverse {
			opts.Sort = opts.Sort.Flip()
		}
		if p.Preset != "" {
			opts.Preset = taskview.Preset(strings.ToLower(p.Preset))
			if !opts.Preset.Valid() {
				return nil, usageErr("unknown preset %q (open, ready, blocked, closed, all)", core.Sanitize(p.Preset))
			}
		}
		if p.Limit < 0 || p.Offset < 0 {
			return nil, usageErr("limit and offset are at least 0")
		}
		snap, err := e.taskSnapshot(ctx, p.Scope, p.MaxAgeMS, p.Cached)
		if err != nil {
			return nil, err
		}
		v := taskview.Build(snap, e.cfg.Now())
		if tree {
			return v.Tree(taskview.TreeOptions{ListOptions: opts}), nil
		}
		rep := v.List(opts).Window(p.Offset, p.Limit)
		if p.Cached {
			rep.Progress = e.reading.Load()
		}
		return rep, nil
	}
}

func (e *Engine) tasksBoard(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		Scope    string `json:"scope"`
		Query    string `json:"query"`
		Group    string `json:"group"`
		Closed   bool   `json:"closed"`
		MaxAgeMS int    `json:"max_age_ms"`
		Cached   bool   `json:"cached"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	bo := taskview.BoardOptions{ShowClosed: p.Closed, Group: strings.ToLower(p.Group)}
	if bo.Group == "" {
		bo.Group = taskview.GroupStatus
	}
	if !slices.Contains(taskview.Groups, bo.Group) {
		return nil, usageErr("unknown grouping %q (%s)", core.Sanitize(p.Group), strings.Join(taskview.Groups, ", "))
	}
	pq, err := query.Parse(p.Query)
	if err != nil {
		return nil, usageErr("bad query: %v", err)
	}
	bo.Query = pq
	snap, err := e.taskSnapshot(ctx, p.Scope, p.MaxAgeMS, p.Cached)
	if err != nil {
		return nil, err
	}
	return taskview.Build(snap, e.cfg.Now()).Board(bo), nil
}

func (e *Engine) tasksShow(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		ID string `json:"id"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	if p.ID == "" {
		return nil, usageErr("tasks.show needs an id")
	}
	var snap core.TaskSnapshot
	var err error
	if proj, _, ok := core.SplitQualifiedID(p.ID); ok { // a task of the All workspaces list: its own project's tracker, text whole
		snap, err = e.projectSnapshot(ctx, proj)
	} else {
		snap, _, err = e.snapshot(ctx)
	}
	if err != nil {
		return nil, err
	}
	rep, ok := taskview.Build(snap, e.cfg.Now()).Detail(p.ID)
	if !ok {
		return nil, failErr(core.CodeNotFound, "no task %q", core.Sanitize(p.ID))
	}
	return rep, nil
}

func (e *Engine) tasksGraph(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		ID    string `json:"id"`
		Whole bool   `json:"whole"`
		Depth int    `json:"depth"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	if p.Depth == 0 {
		p.Depth = 2
	}
	if p.Depth < 1 || p.Depth > 6 || (p.Whole && p.ID != "") {
		return nil, usageErr("graph takes an id or whole, and a depth of 1 to 6")
	}
	var snap core.TaskSnapshot
	var pr core.Providers
	var err error
	proj, _, qualified := core.SplitQualifiedID(p.ID)
	if qualified { // dependencies never cross trackers: the project's own graph
		snap, err = e.projectSnapshot(ctx, proj)
	} else {
		snap, pr, err = e.snapshot(ctx)
	}
	if err != nil {
		return nil, err
	}
	var ins *core.InsightsReport
	if pr.Insights != nil && !qualified { // the marks the TUI draws (of the engine's own tracker), when connected and read cleanly
		if rep := core.ReadInsights(ctx, pr.Insights, pr.InsightsWhy); rep.State == core.Connected && !rep.Empty {
			ins = &rep
		}
	}
	gv := taskview.NewGraphIndex(taskview.Build(snap, e.cfg.Now())).View(taskview.GraphOptions{Focus: p.ID, Depth: p.Depth, Whole: p.Whole, Insights: ins})
	if p.ID != "" && gv.Focus == "" {
		return nil, failErr(core.CodeNotFound, "no task %q", core.Sanitize(p.ID))
	}
	return gv, nil
}

func (e *Engine) tasksHistory(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		ID    string `json:"id"`
		Limit int    `json:"limit"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, err
	}
	if p.Limit == 0 {
		p.Limit = core.HistoryDefaultLimit
	}
	if p.Limit < 1 || p.Limit > core.HistoryMaxLimit {
		return nil, usageErr("limit is 1 to %d", core.HistoryMaxLimit)
	}
	pr, bare, proj, err := e.route(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	if !core.TaskIDRE.MatchString(bare) {
		return nil, usageErr("%q is not a task id", core.Sanitize(truncate(p.ID, 80)))
	}
	src := pr.History
	if src == nil {
		return nil, failErr(core.CodeNotConnected, "tasks: not connected. %s", core.HowToConnectFor(core.DomainTasks))
	}
	rep, err := src.History(ctx, bare, p.Limit)
	if err != nil {
		return nil, fromErr(err)
	}
	if proj != "" {
		rep.ID = p.ID // the id the client asked with, so its screen matches its list
	}
	return rep, nil
}

func (e *Engine) workspace(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := decodeParams(raw, &struct{}{}); err != nil {
		return nil, err
	}
	if w := core.ReadDomains(ctx, e.entries(ctx)).Workspace; w != nil {
		return *w, nil
	}
	return core.WorkspaceReport{}, nil
}

// newSetup is the first-run setup over the detected modules: the configured one, or the real one.
func (e *Engine) newSetup(en []core.Entry) *core.Setup {
	if e.cfg.Setup != nil {
		return e.cfg.Setup(en, e.audit())
	}
	o := core.DefaultSetupOptions()
	o.Audit = e.audit()
	return core.NewSetup(en, o)
}

func (e *Engine) setupState(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := decodeParams(raw, &struct{}{}); err != nil {
		return nil, err
	}
	if e.cfg.Demo { // demo data has no tracker to set up: the steps of a first run, as plans only
		return core.SetupReport{Steps: core.DemoSetupSteps(), PlanDigest: core.DemoDigest(core.SetupDigest(core.DemoSetupStepPlans()))}, nil
	}
	s := e.newSetup(e.entries(ctx, setupNeeds...))
	return core.SetupReport{Steps: s.Steps(ctx), PlanDigest: core.SetupDigest(s.SetupStepPlans(ctx))}, nil
}

func (e *Engine) configShow(_ context.Context, raw json.RawMessage) (any, error) {
	if err := decodeParams(raw, &struct{}{}); err != nil {
		return nil, err
	}
	if e.cfg.Demo { // the real settings file is never read in demo mode
		return core.DemoConfigShow(), nil
	}
	st := e.cfg.Config
	if st.Path == "" {
		p, err := core.DefaultConfigPath()
		if err != nil {
			return nil, fromErr(err)
		}
		st = core.ConfigStore{Path: p}
	}
	// the settings in force: the global file with the project file (the project at the engine's working folder)
	// over it, so a front end honors a project's overrides; sources says which level each value came from
	cwd, _ := os.Getwd()
	eff, err := core.LoadEffective(st, cwd)
	if err != nil {
		return nil, fromErr(err)
	}
	return core.ConfigShow{Path: st.Path, Config: eff.Config, Sources: eff.Sources, ProjectPath: eff.ProjectPath, Notes: eff.Notes}, nil
}

// scan is the project list the global view reads: the roots and settings in force, the user's exclude and include rules applied.
func (e *Engine) scan(ps core.ProjectSource, suggest bool) (core.ProjectDiscovery, error) {
	var roots, extra []string
	var rules core.ScanRules
	if !e.cfg.Demo {
		st := e.cfg.Config
		if st.Path == "" {
			p, err := core.DefaultConfigPath()
			if err != nil {
				return core.ProjectDiscovery{}, fromErr(err)
			}
			st = core.ConfigStore{Path: p}
		}
		cwd, _ := os.Getwd()
		eff, err := core.LoadEffective(st, cwd)
		if err != nil {
			return core.ProjectDiscovery{}, fromErr(err)
		}
		roots, err = core.ResolveRoots(nil, os.Getenv("ABACUS_ROOTS"), eff.Config)
		if errors.Is(err, core.ErrNoRoots) && suggest { // first run: look in the usual project folders, save nothing
			if home, herr := os.UserHomeDir(); herr == nil {
				roots, err = core.SuggestedRoots(home), nil
			}
		}
		if err != nil {
			return core.ProjectDiscovery{}, usageErr("workspaces: %v", err)
		}
		for _, t := range core.DefaultRecentTrackers().List() {
			extra = append(extra, t.Dir)
		}
		rules = eff.Config.ScanRules()
		extra = append(extra, rules.IncludedDirs()...)
	}
	return rules.Apply(e.discover(ps, roots, extra)), nil
}
