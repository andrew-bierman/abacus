package agents

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Pane is one terminal pane of a multiplexer: the pid of the process the pane started and the
// address to reach it.
type Pane struct {
	PID    int
	ID     string // "%5"
	Target string // "work:2.1"
}

// Options carry every outside source of the native feed, so tests supply their own and never
// read the real process list, session files or terminals.
type Options struct {
	FS    fs.FS // rooted at "/" (os.DirFS("/") in a real run); nil means no session files
	Home  string
	Procs func(context.Context) ([]Proc, error)
	Panes func(context.Context) ([]Pane, error)
	Now   func() time.Time
	// RecentWindow is how long a finished session is still listed (as stopped).
	RecentWindow time.Duration
	// AllUsers includes agents run by other users; by default only the current user's are listed.
	AllUsers   bool
	CurrentUID func() int
	// ClaudeConfigDir is the optional absolute directory for the Claude quota file.
	ClaudeConfigDir string
	// OpenCodeDB is the path of OpenCode's session database ("" = its default place under Home or
	// XDG_DATA_HOME); OpenCode reads it. Dirty counts a repository's uncommitted files.
	OpenCodeDB string
	OpenCode   openCodeReader
	Hermes     hermesReader
	Dirty      func(ctx context.Context, dir string) (core.AgentGit, bool)
	// Host samples the machine's own CPU, memory and load; nil means the real machine, sampled by a reader this feed owns.
	Host func(context.Context) core.HostVitals
	// Cswap reads multi-account quota through the external cswap tool (nil = do not call it; the app
	// wires the real reader so tests never reach outside their fixtures).
	Cswap func(context.Context) ([]core.RateLimit, error)
	// CswapTTL is how long a cswap quota read (or failure backoff) is reused within this process:
	// 0 means the default (30 s), negative disables caching.
	CswapTTL time.Duration
}

// Local is the native feed: processes, session files and terminal panes, all read-only.
type Local struct {
	o             Options
	mu            sync.Mutex
	last          scan                  // what the last read saw, for Doctor
	dirty         map[string]dirtyEntry // by directory
	cswap         cswapCache
	transcriptMu  sync.RWMutex
	transcripts   map[transcriptKey]transcriptEntry
	transcriptGen uint64
}

// maxTranscriptCache bounds the number of cached parsed session files retained on a Local feed.
const maxTranscriptCache = 512

type transcriptKey struct {
	harness string
	name    string
}

type transcriptEntry struct {
	size      int64
	modTimeNS int64
	session   session
	seenGen   uint64
}

func (l *Local) beginTranscriptScan() uint64 {
	l.transcriptMu.Lock()
	l.transcriptGen++
	gen := l.transcriptGen
	l.transcriptMu.Unlock()
	return gen
}

// pruneTranscriptCache drops entries unseen for at least two scans so deleted or rotated session
// files cannot accumulate across long-running monitor ticks without racing overlapping scans.
func (l *Local) pruneTranscriptCache(gen uint64) {
	l.transcriptMu.Lock()
	for k, e := range l.transcripts {
		if e.seenGen+2 <= gen {
			delete(l.transcripts, k)
		}
	}
	l.transcriptMu.Unlock()
}

// readCachedSession reuses the parsed session of a regular transcript file when its (size, mtime)
// has not changed since an earlier scan. Non-regular paths and synthetic fixtures with a zero
// ModTime bypass the cache and go directly through openRegular.
func (l *Local) readCachedSession(ctx context.Context, harness string, f fileRef, gen uint64, read func() (session, bool)) (session, bool) {
	cacheable := f.isRegular && !f.mod.IsZero()
	if !cacheable && !f.isRegular && l.o.FS != nil {
		// Resumed Claude sessions construct fileRef{name: ...} without prior ReadDir info.
		if fi, err := fs.Stat(l.o.FS, f.name); err == nil && fi.Mode().IsRegular() && !fi.ModTime().IsZero() {
			f.mod, f.size, f.isRegular = fi.ModTime(), fi.Size(), true
			cacheable = true
		}
	}
	key := transcriptKey{harness: harness, name: f.name}
	modNS := f.mod.UnixNano()
	if cacheable {
		l.transcriptMu.RLock()
		e, ok := l.transcripts[key]
		l.transcriptMu.RUnlock()
		if ok && e.size == f.size && e.modTimeNS == modNS {
			if e.seenGen < gen {
				l.transcriptMu.Lock()
				if cur, still := l.transcripts[key]; still && cur.size == f.size && cur.modTimeNS == modNS && cur.seenGen < gen {
					cur.seenGen = gen
					l.transcripts[key] = cur
				}
				l.transcriptMu.Unlock()
			}
			return cloneSession(e.session), true
		}
	}
	s, ok := read()
	if cacheable && ok && ctx.Err() == nil {
		l.transcriptMu.Lock()
		if l.transcripts == nil {
			l.transcripts = make(map[transcriptKey]transcriptEntry, 32)
		}
		if len(l.transcripts) >= maxTranscriptCache {
			for k, v := range l.transcripts {
				if v.seenGen < gen {
					delete(l.transcripts, k)
				}
			}
		}
		if len(l.transcripts) < maxTranscriptCache {
			l.transcripts[key] = transcriptEntry{
				size:      f.size,
				modTimeNS: modNS,
				session:   cloneSession(s),
				seenGen:   gen,
			}
		}
		l.transcriptMu.Unlock()
	}
	return s, ok
}

type cswapCache struct {
	known   bool
	probing bool
	at      time.Time
	limits  []core.RateLimit
}

type scan struct {
	procs, agents, sessionFiles int
	procErr                     string
	dirs                        []string
	notes                       []string // a source that exists but could not be read
}

// The real sources, as variables so this package's tests can make reaching for them fail loudly.
var (
	realProcs    = scanProcesses
	realPanes    = tmuxPanes
	realOpenCode = readOpenCodeDB
	realHermes   = readHermesDB
	realDirty    = gitDirty
	realHost     = newHostReader
)

// NewLocal returns the native feed. Zero fields of o use the real machine.
func NewLocal(o Options) *Local {
	realHome := o.Home == ""
	if realHome {
		o.Home, _ = os.UserHomeDir()
	}
	if o.OpenCodeDB == "" {
		data := path.Join(o.Home, ".local", "share")
		if x := os.Getenv("XDG_DATA_HOME"); realHome && path.IsAbs(x) {
			data = x
		}
		o.OpenCodeDB = path.Join(data, "opencode", "opencode.db")
	}
	if o.OpenCode == nil {
		o.OpenCode = realOpenCode
	}
	if o.Host == nil {
		o.Host = realHost()
	}
	if o.Hermes == nil {
		o.Hermes = realHermes
	}
	if o.Dirty == nil {
		o.Dirty = realDirty
	}
	if o.FS == nil && o.Home != "" {
		o.FS = defaultFS()
	}
	if o.Procs == nil {
		o.Procs = realProcs
	}
	if o.Panes == nil {
		o.Panes = realPanes
	}
	if o.CurrentUID == nil {
		o.CurrentUID = os.Getuid
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.RecentWindow <= 0 {
		o.RecentWindow = 15 * time.Minute
	}
	return &Local{o: o}
}

func (l *Local) ID() string   { return "agents" }
func (l *Local) Name() string { return "agents" }

// Detect: the native feed needs nothing installed.
func (l *Local) Detect(context.Context) core.Detection { return core.Detection{State: core.Ready} }

func (l *Local) Status(context.Context) core.Status {
	l.mu.Lock()
	n := l.last.agents
	l.mu.Unlock()
	return core.Status{Summary: fmt.Sprintf("%d agent processes", n)}
}

func (l *Local) Doctor(context.Context) []core.Check {
	l.mu.Lock()
	s := l.last
	l.mu.Unlock()
	procs := core.Check{Name: "agent processes", Status: core.StatusOK, Detail: fmt.Sprintf("%d processes read, %d agents", s.procs, s.agents)}
	if s.procErr != "" {
		procs = core.Check{Name: "agent processes", Status: core.StatusWarn, Detail: "the process list could not be read: " + s.procErr}
	}
	files := core.Check{Name: "agent session files", Status: core.StatusOK, Detail: fmt.Sprintf("%d read (%s)", s.sessionFiles, strings.Join(s.dirs, ", "))}
	if len(s.dirs) == 0 {
		files = core.Check{Name: "agent session files", Status: core.StatusSkip, Detail: "no agent session folder found"}
	}
	return []core.Check{procs, files}
}

func rel(p string) string { return strings.TrimPrefix(path.Clean(p), "/") }

func (l *Local) claudeProjects() string { return rel(path.Join(l.o.Home, ".claude", "projects")) }
func (l *Local) codexSessions() string  { return rel(path.Join(l.o.Home, ".codex", "sessions")) }
func (l *Local) piSessions() string     { return rel(path.Join(l.o.Home, ".pi", "agent", "sessions")) }

// The state folders of the other harnesses, under the default home only: a folder moved by the tool's own
// setting (GEMINI_CLI_HOME, COPILOT_HOME, QWEN_HOME, GROK_HOME, HERMES_HOME) is not looked at.
func (l *Local) geminiDir() string { return rel(path.Join(l.o.Home, ".gemini")) }
func (l *Local) copilotSessions() string {
	return rel(path.Join(l.o.Home, ".copilot", "session-state"))
}
func (l *Local) qwenProjects() string { return rel(path.Join(l.o.Home, ".qwen", "projects")) }
func (l *Local) grokDir() string      { return rel(path.Join(l.o.Home, ".grok")) }
func (l *Local) hermesDB() string     { return rel(path.Join(l.o.Home, ".hermes", "state.db")) }
func iso(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// Agents reads the process list, then the session files of the agents it found (and of sessions
// that ended a moment ago). A failed process read still returns the session files, with the error
// so the report can say the process list was missing.
func (l *Local) Agents(ctx context.Context) ([]core.Agent, core.AgentsExtra, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	now := l.o.Now()
	sc := &scan{}
	defer func() { l.mu.Lock(); l.last = *sc; l.mu.Unlock() }()
	var (
		cswapLims    []core.RateLimit
		cswapWG      sync.WaitGroup
		panes        []Pane
		hostSnap     core.HostVitals
		earlyWG      sync.WaitGroup
		hermesPool   map[string][]session
		openCodePool map[string][]session
		hermesScan   scan
		openCodeScan scan
	)
	if l.o.Cswap != nil {
		if cached, ok := l.cachedCswap(now); ok {
			cswapLims = cached
		} else {
			cswapWG.Add(1)
			go func() {
				defer cswapWG.Done()
				// Nobody above this goroutine can recover a panic from it: a reader that panics costs this poll
				// its cswap quota (the status-line reading takes over), not the process.
				_ = core.Recovered(func() { cswapLims = l.readCswap(ctx, now) })
			}()
		}
	}
	earlyWG.Add(4)
	go func() {
		defer earlyWG.Done()
		_ = core.Recovered(func() { panes, _ = l.o.Panes(ctx) }) // no multiplexer is normal
	}()
	go func() {
		defer earlyWG.Done()
		_ = core.Recovered(func() { hostSnap = l.o.Host(ctx) })
	}()
	go func() {
		defer earlyWG.Done()
		_ = core.Recovered(func() { hermesPool = l.hermesSessionsFor(ctx, &hermesScan, now) })
	}()
	go func() {
		defer earlyWG.Done()
		_ = core.Recovered(func() { openCodePool = l.openCodeSessionsFor(ctx, &openCodeScan, now) })
	}()

	procs, perr := l.o.Procs(ctx)
	if perr != nil {
		sc.procErr = core.CleanAgentText(perr.Error(), 120)
	}
	sc.procs = len(procs)
	aps := harnessProcs(procs)
	if !l.o.AllUsers {
		me, kept := l.o.CurrentUID(), aps[:0]
		for _, p := range aps {
			if !p.UIDKnown || me < 0 || p.UID == me {
				kept = append(kept, p)
			}
		}
		aps = kept
	}
	aps = l.corroborated(aps)
	sc.agents = len(aps)
	byPID := map[int]Proc{}
	for _, p := range procs {
		byPID[p.PID] = p
	}
	bud := &budget{left: scanBudget}
	scanGen := l.beginTranscriptScan()

	type harnessScanResult struct {
		harness string
		pool    map[string][]session
		sc      scan
	}
	const budgeted = 3
	procHarnesses := []struct {
		name string
		run  func(*scan) map[string][]session
	}{
		{core.HarnessClaude, func(s *scan) map[string][]session { return l.claudeSessions(ctx, s, aps, bud, now, scanGen) }},
		{core.HarnessCodex, func(s *scan) map[string][]session { return l.codexSessionsFor(ctx, s, aps, bud, now, scanGen) }},
		{core.HarnessPi, func(s *scan) map[string][]session { return l.piSessionsFor(ctx, s, aps, bud, scanGen) }},
		{core.HarnessGemini, func(s *scan) map[string][]session { return l.geminiSessionsFor(ctx, s, aps, scanGen) }},
		{core.HarnessCopilot, func(s *scan) map[string][]session { return l.copilotSessionsFor(ctx, s, aps, now, scanGen) }},
		{core.HarnessQwen, func(s *scan) map[string][]session { return l.qwenSessionsFor(ctx, s, aps, scanGen) }},
	}
	results := make([]harnessScanResult, len(procHarnesses))
	scanOne := func(i int) {
		ph := procHarnesses[i]
		var sub scan
		var pool map[string][]session
		if err := core.Recovered(func() { pool = ph.run(&sub) }); err != nil {
			sub.notes = append(sub.notes, ph.name+" session files could not be read")
		}
		results[i] = harnessScanResult{harness: ph.name, pool: pool, sc: sub}
	}
	var harnessWG sync.WaitGroup
	// Claude, Codex and Pi (the first three) spend one read budget, so they run in order: in
	// parallel, which of them got starved would change from one poll to the next.
	harnessWG.Add(1)
	go func() {
		defer harnessWG.Done()
		for i := range budgeted {
			scanOne(i)
		}
	}()
	for i := budgeted; i < len(procHarnesses); i++ {
		harnessWG.Add(1)
		go func() {
			defer harnessWG.Done()
			scanOne(i)
		}()
	}
	harnessWG.Wait()
	l.pruneTranscriptCache(scanGen)
	earlyWG.Wait()

	pools := make(map[string]map[string][]session, 8)
	mergeScan := func(sub scan) {
		sc.sessionFiles += sub.sessionFiles
		sc.dirs = append(sc.dirs, sub.dirs...)
		sc.notes = append(sc.notes, sub.notes...)
	}
	for _, r := range results {
		pools[r.harness] = r.pool
		mergeScan(r.sc)
	}
	pools[core.HarnessHermes] = hermesPool
	mergeScan(hermesScan)
	pools[core.HarnessOpenCode] = openCodePool
	mergeScan(openCodeScan)

	var extra core.AgentsExtra
	extra.Host = &hostSnap
	gitCache := map[string]gitMeta{}
	used := map[string]bool{}
	var out []core.Agent
	// newest process first, so the newest process gets the newest session of its directory
	sort.SliceStable(aps, func(i, j int) bool { return aps[i].StartUnix > aps[j].StartUnix })
	// a process that names its session gets it first, so a newer one in the same folder cannot take it
	resumed := map[int]session{} // by index in aps
	for i, p := range aps {
		if p.Harness != core.HarnessClaude {
			continue
		}
		if id := l.claudeSessionID(p); id != "" {
			if s, ok := takeSession(pools[p.Harness]["resume:"+id], used, time.Time{}); ok {
				resumed[i] = s
			}
		}
	}
	panesByPID := indexPanes(panes)
	for i, p := range aps {
		a := core.Agent{Harness: p.Harness, PID: p.PID, Cwd: p.Cwd, State: core.AgentUnknown, Source: core.EvidenceProcess}
		if pool := pools[p.Harness]; pool != nil {
			s, ok := resumed[i]
			if !ok {
				s, ok = takeSession(pool[p.Cwd], used, time.Unix(p.StartUnix, 0).Add(-10*time.Second))
			}
			if ok {
				a = withSession(a, s, now)
			}
		}
		if s, ok := l.claudeStateOf(p); ok {
			s.apply(&a)
		}
		if p.Harness == core.HarnessClaude && a.SessionID != "" {
			a.Background = l.claudeSubagents(a.Cwd, a.SessionID, now)
		}
		a.Term = termOfIndexed(p.PID, byPID, panesByPID)
		a.OuterSession = launchedSession(p.PID, byPID)
		l.fillGitCached(&a, gitCache)
		out = append(out, a)
	}
	// sessions that ended a moment ago, or whose process could not be matched
	for _, h := range []string{core.HarnessClaude, core.HarnessCodex, core.HarnessPi, core.HarnessOpenCode, core.HarnessGemini, core.HarnessCopilot, core.HarnessQwen, core.HarnessHermes} {
		for _, ss := range pools[h] {
			for _, s := range ss {
				if used[s.ID] || now.Sub(s.ModTime) > l.o.RecentWindow {
					continue
				}
				a := withSession(core.Agent{Harness: h, Cwd: s.Cwd}, s, now)
				if perr == nil { // the process list was read and has no such process
					a.State = core.AgentStopped
				}
				l.fillGitCached(&a, gitCache)
				out = append(out, a)
			}
		}
	}
	l.fillDirty(ctx, out)
	cswapWG.Wait()
	extra.RateLimits = l.rateLimitsWithCswap(pools, cswapLims)
	for i := range extra.RateLimits {
		extra.RateLimits[i].Stale = core.RateLimitStale(extra.RateLimits[i].UpdatedAt, now)
	}
	for i := range out {
		out[i].ID = core.AgentID(out[i])
	}
	var errs []error
	if perr != nil {
		errs = append(errs, fmt.Errorf("the process list could not be read: %w", perr))
	}
	for _, n := range sc.notes {
		errs = append(errs, errors.New(n))
	}
	return out, extra, errors.Join(errs...)
}

func takeSession(ss []session, used map[string]bool, notBefore time.Time) (session, bool) {
	for _, s := range ss {
		if !used[s.ID] && !s.ModTime.Before(notBefore) {
			used[s.ID] = true
			return s, true
		}
	}
	return session{}, false
}

func withSession(a core.Agent, s session, now time.Time) core.Agent {
	a.SessionID, a.Model, a.Task, a.Tokens = s.ID, s.Model, s.Task, s.Tokens
	a.ContextTokens, a.ContextWindow, a.TurnTokens, a.CostUSD = s.Context, s.Window, s.Turns, s.Cost
	a.State, a.Source, a.LastActivity = inferState(s, now), core.EvidenceTranscript, iso(s.ModTime)
	a.Branch, a.Name = s.Branch, s.Name
	if a.Cwd == "" {
		a.Cwd = s.Cwd
	}
	return a
}

type gitMeta struct {
	repo, branch, worktree string
}

// fillGit sets the repository, branch and worktree from the directory's own git files.
func (l *Local) fillGit(a *core.Agent) {
	l.fillGitCached(a, nil)
}

func (l *Local) fillGitCached(a *core.Agent, cache map[string]gitMeta) {
	if a.Cwd == "" || l.o.FS == nil {
		return
	}
	var m gitMeta
	if cache != nil {
		var ok bool
		if m, ok = cache[a.Cwd]; !ok {
			m.repo, m.branch, m.worktree = gitInfo(l.o.FS, a.Cwd)
			cache[a.Cwd] = m
		}
	} else {
		m.repo, m.branch, m.worktree = gitInfo(l.o.FS, a.Cwd)
	}
	a.Repo, a.Worktree = m.repo, m.worktree
	if m.branch != "" {
		a.Branch = m.branch
	}
}

// Enrich fills Repo, Branch and Worktree of agents another feed found, from the same files.
func (l *Local) Enrich(list []core.Agent) {
	cache := make(map[string]gitMeta, len(list))
	for i := range list {
		if list[i].Repo == "" {
			l.fillGitCached(&list[i], cache)
		}
	}
}

// claudeSessions reads, for each directory a Claude Code process runs in, the newest session
// files of that directory's project folder.
func (l *Local) claudeSessions(ctx context.Context, sc *scan, aps []agentProc, b *budget, now time.Time, gen uint64) map[string][]session {
	out := map[string][]session{}
	if l.o.FS == nil {
		return out
	}
	root := l.claudeProjects()
	if _, err := fs.Stat(l.o.FS, root); err == nil {
		sc.dirs = append(sc.dirs, "Claude Code")
	}
	// A file wanted twice (resumed by id, newest of its folder, recently finished) is read once: a second read
	// would use up the limits and starve the sessions after it.
	type parsed struct {
		s  session
		ok bool
	}
	done := map[string]parsed{}
	read := func(f fileRef) (session, bool) {
		if r, ok := done[f.name]; ok {
			return r.s, r.ok
		}
		if sc.sessionFiles >= maxFilesParsed || ctx.Err() != nil {
			return session{}, false
		}
		sc.sessionFiles++
		s, ok := l.readCachedSession(ctx, core.HarnessClaude, f, gen, func() (session, bool) {
			return readClaude(l.o.FS, f, b)
		})
		done[f.name] = parsed{s, ok}
		return s, ok
	}
	for _, p := range aps {
		if p.Harness != core.HarnessClaude {
			continue
		}
		if id := l.claudeSessionID(p); id != "" && out["resume:"+id] == nil { // a resumed session may not have written since the process started
			if s, ok := read(fileRef{name: path.Join(root, encodeClaudeDir(p.Cwd), id+".jsonl")}); ok {
				s.Cwd = p.Cwd
				out["resume:"+id] = []session{s}
			}
		}
		if out[p.Cwd] != nil {
			continue
		}
		for _, f := range newest(l.o.FS, path.Join(root, encodeClaudeDir(p.Cwd)), 8) {
			if s, ok := read(f); ok && (s.Cwd == "" || s.Cwd == p.Cwd) {
				s.Cwd = p.Cwd
				out[p.Cwd] = append(out[p.Cwd], s)
			}
		}
		if out[p.Cwd] == nil {
			out[p.Cwd] = []session{}
		}
	}
	// recently finished sessions anywhere
	ents, _ := fs.ReadDir(l.o.FS, root)
	var recent []fileRef
	for i, e := range ents {
		if i >= maxListed || !e.IsDir() {
			continue
		}
		for _, f := range newest(l.o.FS, path.Join(root, e.Name()), 3) {
			if now.Sub(f.mod) <= l.o.RecentWindow {
				recent = append(recent, f)
			}
		}
	}
	sort.Slice(recent, func(i, j int) bool { return recent[i].mod.After(recent[j].mod) })
	for _, f := range recent {
		if s, ok := read(f); ok && s.Cwd != "" {
			if !hasSession(out[s.Cwd], s.ID) {
				out[s.Cwd] = append(out[s.Cwd], s)
			}
		}
	}
	for _, ss := range out {
		sort.SliceStable(ss, func(i, j int) bool { return ss[i].ModTime.After(ss[j].ModTime) })
	}
	return out
}

func hasSession(l []session, id string) bool {
	for _, s := range l {
		if s.ID == id {
			return true
		}
	}
	return false
}

// codexSessionsFor reads Codex session files from the last three days' folders.
func (l *Local) codexSessionsFor(ctx context.Context, sc *scan, aps []agentProc, b *budget, now time.Time, gen uint64) map[string][]session {
	out := map[string][]session{}
	if l.o.FS == nil {
		return out
	}
	root := l.codexSessions()
	if _, err := fs.Stat(l.o.FS, root); err != nil {
		return out
	}
	sc.dirs = append(sc.dirs, "Codex")
	var files []fileRef
	for d := 0; d < 3; d++ {
		day := now.AddDate(0, 0, -d).Local()
		files = append(files, newest(l.o.FS, path.Join(root, day.Format("2006"), day.Format("01"), day.Format("02")), 40)...)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	for _, f := range files {
		if sc.sessionFiles >= maxFilesParsed || ctx.Err() != nil {
			break
		}
		sc.sessionFiles++
		if s, ok := l.readCachedSession(ctx, core.HarnessCodex, f, gen, func() (session, bool) {
			return readCodex(l.o.FS, f, b)
		}); ok {
			out[s.Cwd] = append(out[s.Cwd], s)
		}
	}
	for _, ss := range out {
		sort.SliceStable(ss, func(i, j int) bool { return ss[i].ModTime.After(ss[j].ModTime) })
	}
	return out
}

// resumeID is the session id of `claude --resume ID` or `-r ID` ("" when the process is not one).
func resumeID(args []string) string {
	for i, a := range args {
		if (a == "--resume" || a == "-r" || a == "--session-id") && i+1 < len(args) && sessionIDRE.MatchString(args[i+1]) {
			return args[i+1]
		}
	}
	return ""
}

var sessionIDRE = regexp.MustCompile(`^[0-9a-fA-F-]{8,64}$`)

func indexPanes(panes []Pane) map[int]Pane {
	if len(panes) == 0 {
		return nil
	}
	by := make(map[int]Pane, len(panes))
	for _, p := range panes {
		by[p.PID] = p
	}
	return by
}

// termOf finds the terminal a process runs in. A Rex block wins; otherwise it is the tmux pane whose
// own process is the process or one of its ancestors.
func termOf(pid int, procs map[int]Proc, panes []Pane) *core.TermRef {
	return termOfIndexed(pid, procs, indexPanes(panes))
}

func termOfIndexed(pid int, procs map[int]Proc, by map[int]Pane) *core.TermRef {
	if b := procs[pid].RexBlock; b != "" && inRexBlock(pid, procs) {
		return &core.TermRef{Kind: core.TermRex, Ref: b, Command: "rex focus -s " + b + " " + b}
	}
	if len(by) == 0 {
		return nil
	}
	for cur, i := pid, 0; cur > 1 && i < 16; i++ {
		if p, ok := by[cur]; ok {
			return &core.TermRef{Kind: core.TermTmux, Ref: p.Target, Command: "tmux switch-client -t " + p.ID}
		}
		cur = procs[cur].PPID
	}
	return nil
}

// piSessionsFor reads, for each directory a pi process runs in, the newest session files of that
// directory's folder.
func (l *Local) piSessionsFor(ctx context.Context, sc *scan, aps []agentProc, b *budget, gen uint64) map[string][]session {
	out := map[string][]session{}
	if l.o.FS == nil {
		return out
	}
	root := l.piSessions()
	if _, err := fs.Stat(l.o.FS, root); err != nil {
		return out
	}
	sc.dirs = append(sc.dirs, "pi")
	for _, p := range aps {
		if p.Harness != core.HarnessPi || p.Cwd == "" || out[p.Cwd] != nil {
			continue
		}
		out[p.Cwd] = []session{}
		for _, f := range newest(l.o.FS, path.Join(root, encodePiDir(p.Cwd)), 4) {
			if sc.sessionFiles >= maxFilesParsed || ctx.Err() != nil {
				break
			}
			sc.sessionFiles++
			if s, ok := l.readCachedSession(ctx, core.HarnessPi, f, gen, func() (session, bool) {
				return readPi(l.o.FS, f, b)
			}); ok {
				s.Cwd = p.Cwd
				out[p.Cwd] = append(out[p.Cwd], s)
			}
		}
	}
	return out
}

// openCodeWindow is how far back the session database is asked for rows.
const openCodeWindow = 7 * 24 * time.Hour

// maxOpenCodeDB is the largest database file that is opened (2 GiB).
const maxOpenCodeDB = 2 << 30

// openCodeSessionsFor reads OpenCode's session database when there is one: a regular file only,
// opened read-only, bounded to the newest rows. A subagent's own session (one with a parent) is not an
// agent of its own. A database this build cannot read is a note, not a failure.
func (l *Local) openCodeSessionsFor(ctx context.Context, sc *scan, now time.Time) map[string][]session {
	out := map[string][]session{}
	if l.o.FS == nil {
		return out
	}
	name := rel(l.o.OpenCodeDB)
	fi, err := fs.Stat(l.o.FS, name)
	if err != nil || !fi.Mode().IsRegular() {
		return out
	}
	if fi.Size() > maxOpenCodeDB {
		sc.notes = append(sc.notes, "the OpenCode session database is too large to read")
		return out
	}
	sc.dirs = append(sc.dirs, "OpenCode")
	rows, err := l.o.OpenCode(ctx, l.o.OpenCodeDB, now.Add(-openCodeWindow), 50)
	if err != nil {
		if !errors.Is(err, errNoOpenCodeSessions) {
			sc.notes = append(sc.notes, "the OpenCode session database could not be read: "+core.CleanAgentText(err.Error(), 120))
		}
		return out
	}
	for _, r := range rows {
		if r.ParentID != "" || r.Dir == "" {
			continue
		}
		sc.sessionFiles++
		s := r.asSession()
		out[s.Cwd] = append(out[s.Cwd], s)
	}
	return out
}

// cswapTTL is how long a `cswap list --json` read (or failure backoff) is reused: spawning the
// external CLI on every 2-second monitor tick would add hundreds of milliseconds per frame.
const cswapTTL = 30 * time.Second

func (l *Local) cswapCacheTTL() time.Duration {
	if l.o.CswapTTL < 0 {
		return 0
	}
	if l.o.CswapTTL > 0 {
		return l.o.CswapTTL
	}
	return cswapTTL
}

// cachedCswap returns the cached cswap limits when fresh or when another probe is already running.
func (l *Local) cachedCswap(now time.Time) ([]core.RateLimit, bool) {
	ttl := l.cswapCacheTTL()
	l.mu.Lock()
	defer l.mu.Unlock()
	if ttl > 0 && l.cswap.known && now.Sub(l.cswap.at) < ttl {
		return cloneRateLimits(l.cswap.limits), true
	}
	if l.cswap.probing {
		return cloneRateLimits(l.cswap.limits), true
	}
	return nil, false
}

// readCswap reads multi-account Claude quota through Options.Cswap, reusing recent reads and
// coalescing overlapping probes so steady-state polling does not repeatedly spawn cswap.
func (l *Local) readCswap(ctx context.Context, now time.Time) []core.RateLimit {
	if l.o.Cswap == nil {
		return nil
	}
	ttl := l.cswapCacheTTL()
	l.mu.Lock()
	if ttl > 0 && l.cswap.known && now.Sub(l.cswap.at) < ttl {
		cached := cloneRateLimits(l.cswap.limits)
		l.mu.Unlock()
		return cached
	}
	if l.cswap.probing {
		cached := cloneRateLimits(l.cswap.limits)
		l.mu.Unlock()
		return cached
	}
	l.cswap.probing = true
	l.mu.Unlock()

	var (
		lims []core.RateLimit
		err  error
		done bool
	)
	defer func() {
		if !done {
			l.mu.Lock()
			l.cswap.probing = false
			l.mu.Unlock()
		}
	}()
	lims, err = l.o.Cswap(ctx)

	l.mu.Lock()
	l.cswap.probing = false
	done = true
	if err == nil {
		l.cswap.limits = cloneRateLimits(lims)
		l.cswap.at = now
		l.cswap.known = true
		out := cloneRateLimits(lims)
		l.mu.Unlock()
		return out
	}
	if ctx.Err() != nil {
		// Caller canceled: keep the last settled limits without extending backoff.
		out := cloneRateLimits(l.cswap.limits)
		l.mu.Unlock()
		return out
	}
	// Non-canceled failure (missing/broken cswap): clear cached limits so status-line fallback
	// takes over, and back off for the TTL instead of re-spawning cswap every tick.
	l.cswap.limits = nil
	l.cswap.at = now
	l.cswap.known = true
	l.mu.Unlock()
	return nil
}

func cloneRateLimits(in []core.RateLimit) []core.RateLimit {
	if len(in) == 0 {
		return nil
	}
	cloneF := func(p *float64) *float64 {
		if p == nil {
			return nil
		}
		v := *p
		return &v
	}
	cloneB := func(p *bool) *bool {
		if p == nil {
			return nil
		}
		v := *p
		return &v
	}
	out := make([]core.RateLimit, len(in))
	for i, l := range in {
		l.FiveHourPct = cloneF(l.FiveHourPct)
		l.SevenDayPct = cloneF(l.SevenDayPct)
		l.FiveHourExpectedPct = cloneF(l.FiveHourExpectedPct)
		l.FiveHourAheadOfPace = cloneB(l.FiveHourAheadOfPace)
		l.FiveHourWillLast = cloneB(l.FiveHourWillLast)
		l.SevenDayExpectedPct = cloneF(l.SevenDayExpectedPct)
		l.SevenDayAheadOfPace = cloneB(l.SevenDayAheadOfPace)
		l.SevenDayWillLast = cloneB(l.SevenDayWillLast)
		out[i] = l
	}
	return out
}

// rateLimits is each harness account's limits as the files recorded them (Codex's from the newest
// event that carried them), plus every Claude account cswap reports. The status-line reading is the
// fallback for Claude when cswap is absent or has no accounts.
func (l *Local) rateLimits(ctx context.Context, pools map[string]map[string][]session) []core.RateLimit {
	return l.rateLimitsWithCswap(pools, l.readCswap(ctx, l.o.Now()))
}

func (l *Local) rateLimitsWithCswap(pools map[string]map[string][]session, cswapLims []core.RateLimit) []core.RateLimit {
	var out []core.RateLimit
	var best *quotaRead
	for _, ss := range pools[core.HarnessCodex] {
		for _, s := range ss {
			if s.Quota != nil && (best == nil || s.Quota.Updated.After(best.Updated)) {
				best = s.Quota
			}
		}
	}
	if best != nil {
		out = append(out, best.limit(core.HarnessCodex))
	}
	haveCswap := false
	if len(cswapLims) > 0 {
		out = append(out, cswapLims...)
		haveCswap = true
	}
	if l.o.FS == nil {
		return out
	}
	configDir := path.Clean(l.o.ClaudeConfigDir)
	var claude quotaRead
	var found bool
	if path.IsAbs(configDir) {
		claude, found = readClaudeQuota(l.o.FS, rel(configDir))
	}
	if defaultDir := path.Join(l.o.Home, ".claude"); l.o.Home != "" && defaultDir != configDir {
		if q, ok := readClaudeQuota(l.o.FS, rel(defaultDir)); ok && (!found || q.Updated.After(claude.Updated)) {
			claude, found = q, true
		}
	}
	if found && !haveCswap {
		out = append(out, claude.limit(core.HarnessClaude))
	}
	return out
}

// dirtyTTL is how long a directory's uncommitted-file count is reused: a status read is the one
// expensive thing a refresh does.
const (
	dirtyTTL     = 15 * time.Second
	dirtyWorkers = 4
	maxDirty     = 24 // directories asked about in one read
)

type dirtyEntry struct {
	git core.AgentGit
	ok  bool
	at  time.Time
}

// fillDirty sets Git on every agent that runs inside a repository, from at most maxDirty distinct
// directories, a few at a time, reusing a recent answer. A directory that could not be read leaves the
// agent's counts unknown.
func (l *Local) fillDirty(ctx context.Context, list []core.Agent) {
	now := l.o.Now()
	var todo []string
	seen := map[string]bool{}
	l.mu.Lock()
	for _, a := range list {
		d := a.Cwd
		if a.Repo == "" || !path.IsAbs(d) || seen[d] || len(seen) >= maxDirty {
			continue
		}
		seen[d] = true
		if e, ok := l.dirty[d]; !ok || now.Sub(e.at) > dirtyTTL {
			todo = append(todo, d)
		}
	}
	l.mu.Unlock()
	var wg sync.WaitGroup
	sem := make(chan struct{}, dirtyWorkers)
	for _, d := range todo {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			var (
				g  core.AgentGit
				ok bool
			)
			// As the cswap read: this runs where the caller's recovery cannot see a panic, so a counter that
			// panics leaves this agent's counts unknown (and retries them later), not the process down.
			_ = core.Recovered(func() { g, ok = l.o.Dirty(ctx, d) })
			if !ok && ctx.Err() != nil { // a cancelled count says nothing about the folder
				return
			}
			l.mu.Lock()
			if l.dirty == nil {
				l.dirty = map[string]dirtyEntry{}
			}
			l.dirty[d] = dirtyEntry{g, ok, now}
			l.mu.Unlock()
		}()
	}
	wg.Wait()
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range list {
		if e, ok := l.dirty[list[i].Cwd]; ok && e.ok && seen[list[i].Cwd] {
			g := e.git
			list[i].Git = &g
		}
	}
}

// aiderFiles are what aider leaves in the directory it ran in.
var aiderFiles = []string{".aider.chat.history.md", ".aider.input.history", ".aider.tags.cache.v4"}

// corroborated drops a process that was matched by a bare, common executable name ("pi", "aider")
// unless something else says it is that agent: pi's session folder for its directory exists, or aider's
// history files are there. Without the file system nothing can be corroborated and such a process is
// not listed; a process named by its package path (a strong match) is kept as it is.
func (l *Local) corroborated(aps []agentProc) []agentProc {
	out := aps[:0:0]
	for _, p := range aps {
		if !p.Weak || l.vouched(p) {
			out = append(out, p)
		}
	}
	return out
}

func (l *Local) vouched(p agentProc) bool {
	if l.o.FS == nil {
		return false
	}
	// Machine-level evidence: the tool's documented state folder (or database) exists for this user.
	// It cannot tell which directory the process works in, so it is weaker than pi's per-directory folder.
	isDir := func(name string) bool { fi, err := fs.Stat(l.o.FS, name); return err == nil && fi.IsDir() }
	switch p.Harness {
	case core.HarnessCopilot:
		return isDir(l.copilotSessions())
	case core.HarnessGrok:
		return isDir(l.grokDir())
	case core.HarnessHermes:
		fi, err := fs.Stat(l.o.FS, l.hermesDB())
		return err == nil && fi.Mode().IsRegular()
	}
	if !path.IsAbs(p.Cwd) {
		return false
	}
	switch p.Harness {
	case core.HarnessQwen:
		return isDir(path.Join(l.qwenProjects(), encodeClaudeDir(p.Cwd)))
	case core.HarnessPi:
		fi, err := fs.Stat(l.o.FS, path.Join(l.piSessions(), encodePiDir(p.Cwd)))
		return err == nil && fi.IsDir()
	case core.HarnessAider:
		for _, f := range aiderFiles {
			if fi, err := fs.Stat(l.o.FS, rel(path.Join(p.Cwd, f))); err == nil && fi.Mode().IsRegular() {
				return true
			}
		}
	}
	return false
}
