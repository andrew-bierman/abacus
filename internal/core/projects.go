package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Global view: every tracker below one or more root folders read as one list. Users call a project folder
// that holds its own tracker a "workspace" (the JSON field and the screens); the code says Project because
// Workspace is already the terminal-workspace domain. See docs/design/2026-12-07-plan-global-view.md.

// Discovery limits. They are constants, not settings: a scan that can be widened by a setting is a scan a
// cloned repository could widen.
const (
	MaxScanDepth    = 4     // directories below a root that are looked into
	MaxScanDirs     = 20000 // directories visited in one scan
	MaxProjects     = 2000  // trackers listed in one scan
	MaxRoots        = 16
	ProjectReaders  = 8    // trackers read at once
	MaxScanNotes    = 20   // roots and trackers reported as unreadable or refused; the rest are counted
	scanEntryBudget = 5000 // folders looked into below one folder
	walkWorkers     = ProjectReaders
	walkBatchSize   = walkWorkers * 4
)

// ProjectReadTimeout bounds one tracker's read (change check and export): a slow or hung tracker becomes
// that project's warning and never holds up the others. A variable so tests can shorten it.
var ProjectReadTimeout = 30 * time.Second

// scanSkip are directories never entered: dependencies and build output, which hold copies of trackers
// at best. Hidden directories are skipped too (a tracker's own .beads is only tested, never entered), and so
// are folders starting with "_" and *.bak / *.backup (scratch and backup copies by convention). A folder the
// scan skips can still be listed by naming it in the include setting.
var scanSkip = map[string]bool{"node_modules": true, "vendor": true, "target": true, "dist": true, "build": true, "Pods": true}

func scanSkipped(name string) bool {
	return scanSkip[name] || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") ||
		strings.HasSuffix(name, ".bak") || strings.HasSuffix(name, ".backup")
}

// Project is one discovered tracker: the folder that holds .beads.
type Project struct {
	Name   string `json:"name"`   // short, unique among the list (a parent folder is added on a clash)
	Dir    string `json:"dir"`    // absolute
	Source string `json:"source"` // root (found by the scan) or recent (a tracker the user opened)
	// LambeConfig and LeaseConfig are the project-level files of the other tools, when the project has
	// them (.lambe/config.yaml, .beads-lease/config.json): found, never created, never written.
	LambeConfig string `json:"lambe_config,omitempty"`
	LeaseConfig string `json:"lease_config,omitempty"`
}

// projectSidecar is path when it is a regular file, else "".
func projectSidecar(dir ...string) string {
	p := filepath.Join(dir...)
	if fi, err := os.Lstat(p); err == nil && fi.Mode().IsRegular() {
		return p
	}
	return ""
}

// ProjectDiscovery is the outcome of a scan.
type ProjectDiscovery struct {
	Roots     []string // the folders that were scanned
	Projects  []Project
	Truncated bool     // a limit was reached: the list may be incomplete
	Excluded  int      // trackers the user's exclude setting hid
	Notes     []string // roots that could not be read, trackers that were refused
}

// ProjectSource is what a Tasks provider offers for the global view: which trackers there are and a reader
// for each. bd implements it from disk; the demo provider from fixtures.
type ProjectSource interface {
	DiscoverProjects(roots, extra []string) ProjectDiscovery
	SourceFor(p Project) TaskSource
}

// ErrNoRoots says the global view has nothing to scan.
var ErrNoRoots = errors.New("roots are not set: pass --root DIR, set ABACUS_ROOTS, or run: abacus config set roots DIR")

// suggestedRootNames are the folders people usually keep their projects in, relative to the home directory.
var suggestedRootNames = []string{"Code", "Developer", "dev", "Projects", "projects", "src", "repos", "work", "GitHub", "git"}

// SuggestedRoots are the usual project folders that exist under home. A guess to look in, never saved:
// it only lets a first-run screen show what abacus would find before anyone chooses a folder.
func SuggestedRoots(home string) []string {
	var out []string
	for _, n := range suggestedRootNames {
		if d := filepath.Join(home, n); isDir(d) {
			out = append(out, d)
		}
	}
	return out
}

// ResolveRoots is the folders to scan: --root, else ABACUS_ROOTS, else the global setting, else the
// usual project folders under the home directory (~/Code and the like; a guess, never saved).
func ResolveRoots(flag []string, env string, cfg Config) ([]string, error) {
	raw := flag
	if len(raw) == 0 && env != "" {
		raw = filepath.SplitList(env)
	}
	if len(raw) == 0 {
		raw = cfg.Roots
	}
	if len(raw) == 0 {
		if home, err := os.UserHomeDir(); err == nil {
			raw = SuggestedRoots(home)
		}
	}
	var out []string
	for _, r := range raw {
		r, err := cleanRoot(r)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return nil, ErrNoRoots
	}
	if len(out) > MaxRoots {
		return nil, fmt.Errorf("at most %d roots", MaxRoots)
	}
	return out, nil
}

func cleanRoot(r string) (string, error) {
	if r == "" || !filepath.IsAbs(r) || Sanitize(r) != r {
		return "", fmt.Errorf("a root is an absolute folder path, got %q", Sanitize(r))
	}
	return filepath.Clean(r), nil
}

// DiscoverProjects scans roots breadth first for folders that hold a tracker (.beads/metadata.json), within
// the limits above, and adds the extra single trackers (the recent list). It never follows a symlink, never
// enters a tracker it found, and reads nothing but directory listings and one stat per candidate. A root that
// is itself a symlink is resolved once, because the user named it.
func DiscoverProjects(roots, extra []string) ProjectDiscovery {
	d := ProjectDiscovery{Roots: roots}
	seen := map[string]bool{}
	addResolved := func(dir, source string) bool {
		if seen[dir] {
			return true
		}
		if len(d.Projects) >= MaxProjects {
			d.Truncated = true
			return false
		}
		seen[dir] = true
		d.Projects = append(d.Projects, Project{Dir: dir, Source: source})
		return true
	}
	add := func(dir, source string) bool {
		return addResolved(sharedTrackerDir(dir), source)
	}
	note := func(root string, err error) {
		d.Notes = append(d.Notes, fmt.Sprintf("%s: %s", Sanitize(filepath.Base(root)), Sanitize(shortErr(err))))
	}
	if discoverWalk(roots, MaxScanDirs, note, func(trackerDir string) bool {
		return addResolved(trackerDir, "root") // a tracker's own subfolders are not scanned
	}) {
		d.Truncated = true
	}
	for _, x := range extra {
		if x = filepath.Clean(x); filepath.IsAbs(x) && HasOwnTracker(x) {
			if real, err := filepath.EvalSymlinks(x); err == nil && !add(real, "recent") {
				break
			}
		}
	}
	type validatedProject struct {
		project Project
		note    string
		ok      bool
	}
	validateOne := func(p Project) validatedProject {
		if _, err := ValidateTrackerDir(p.Dir); err != nil {
			return validatedProject{
				note: fmt.Sprintf("%s: %s", Sanitize(filepath.Base(p.Dir)), Sanitize(err.Error())),
			}
		}
		p.LambeConfig = projectSidecar(p.Dir, ".lambe", "config.yaml")
		p.LeaseConfig = projectSidecar(p.Dir, ".beads-lease", "config.json")
		return validatedProject{project: p, ok: true}
	}
	var ok []Project
	if len(d.Projects) < ProjectReaders {
		for _, p := range d.Projects {
			v := validateOne(p)
			if !v.ok {
				d.Notes = append(d.Notes, v.note)
				continue
			}
			ok = append(ok, v.project)
		}
	} else {
		results := make([]validatedProject, len(d.Projects))
		workers := min(len(d.Projects), ProjectReaders)
		var next atomic.Int64
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for {
					idx := int(next.Add(1) - 1)
					if idx >= len(d.Projects) {
						return
					}
					results[idx] = validateOne(d.Projects[idx])
				}
			}()
		}
		wg.Wait()
		ok = make([]Project, 0, len(d.Projects))
		for _, v := range results {
			if !v.ok {
				d.Notes = append(d.Notes, v.note)
				continue
			}
			ok = append(ok, v.project)
		}
	}
	d.Projects = nameProjects(ok)
	if len(d.Notes) > MaxScanNotes { // a tree of thousands must not print thousands of lines
		more := len(d.Notes) - MaxScanNotes
		d.Notes = append(d.Notes[:MaxScanNotes:MaxScanNotes], fmt.Sprintf("and %d more not listed", more))
	}
	return d
}

type walkItem struct {
	dir   string
	depth int
	root  string // the root as the user named it, on a root's own item
}

type scanResult struct {
	names []string
	cut   bool
	err   error
}

type probeScanResult struct {
	isTracker  bool
	trackerDir string
	names      []string
	cut        bool
	err        error
}

func initWalkRoots(roots []string, note func(root string, err error)) ([]walkItem, map[string]bool) {
	var level []walkItem
	var infos []os.FileInfo
	isRoot := make(map[string]bool, len(roots))
	for _, root := range roots {
		real, err := filepath.EvalSymlinks(root)
		var fi os.FileInfo
		if err == nil {
			fi, err = os.Stat(real)
		}
		if err != nil {
			note(root, err)
			continue
		}
		// the same folder under another name: a link, or another case on a file system that ignores it
		if slices.ContainsFunc(infos, func(o os.FileInfo) bool { return os.SameFile(o, fi) }) {
			continue
		}
		infos = append(infos, fi)
		isRoot[real] = true
		level = append(level, walkItem{dir: real, depth: 0, root: root})
	}
	return level, isRoot
}

func scanDirsBatch(items []walkItem) []scanResult {
	res := make([]scanResult, len(items))
	if len(items) == 0 {
		return res
	}
	if len(items) == 1 {
		res[0].names, res[0].cut, res[0].err = scanFolders(items[0].dir, scanEntryBudget)
		return res
	}
	workers := min(len(items), walkWorkers)
	var next atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for {
				idx := int(next.Add(1) - 1)
				if idx >= len(items) {
					return
				}
				res[idx].names, res[idx].cut, res[idx].err = scanFolders(items[idx].dir, scanEntryBudget)
			}
		}()
	}
	wg.Wait()
	return res
}

func probeAndScanBatch(items []walkItem, skipScan bool) []probeScanResult {
	res := make([]probeScanResult, len(items))
	if len(items) == 0 {
		return res
	}
	runOne := func(idx int) {
		it := items[idx]
		if HasOwnTracker(it.dir) {
			res[idx].isTracker = true
			res[idx].trackerDir = sharedTrackerDir(it.dir)
			return
		}
		if it.depth >= MaxScanDepth || (skipScan && it.root == "") {
			return
		}
		res[idx].names, res[idx].cut, res[idx].err = scanFolders(it.dir, scanEntryBudget)
	}
	if len(items) == 1 {
		runOne(0)
		return res
	}
	workers := min(len(items), walkWorkers)
	var next atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for {
				idx := int(next.Add(1) - 1)
				if idx >= len(items) {
					return
				}
				runOne(idx)
			}
		}()
	}
	wg.Wait()
	return res
}

// discoverWalk is walkRoots specialized for DiscoverProjects: it checks HasOwnTracker, resolves linked
// worktrees via sharedTrackerDir, and lists non-tracker directories concurrently in bounded BFS batches
// while delivering trackers and notes in exact deterministic breadth-first order.
func discoverWalk(roots []string, maxDirs int, note func(root string, err error), onTracker func(trackerDir string) bool) (truncated bool) {
	level, isRoot := initWalkRoots(roots, note)
	totalQueued := len(level)
	for len(level) > 0 {
		var nextLevel []walkItem
		for start := 0; start < len(level); start += walkBatchSize {
			batch := level[start:min(start+walkBatchSize, len(level))]
			results := probeAndScanBatch(batch, truncated && totalQueued >= maxDirs)
			for i, it := range batch {
				r := results[i]
				if r.isTracker {
					if !onTracker(r.trackerDir) {
						return truncated
					}
					continue
				}
				if it.depth >= MaxScanDepth {
					continue
				}
				if r.err != nil {
					if it.root != "" {
						note(it.root, r.err)
					}
					continue
				}
				truncated = truncated || r.cut
				for _, n := range r.names {
					p := filepath.Join(it.dir, n)
					if isRoot[p] {
						continue // queued already, from the top, so it is looked into at least as deep
					}
					if totalQueued >= maxDirs {
						truncated = true
						break
					}
					totalQueued++
					nextLevel = append(nextLevel, walkItem{dir: p, depth: it.depth + 1})
				}
			}
		}
		level = nextLevel
	}
	return truncated
}

// walkRoots visits the folders of all roots together, breadth first, so the shallow folders of every root come
// before the deep ones of any, at most maxDirs in all. visit says whether to look inside the folder and whether
// to go on at all. A folder reached from two roots is visited once. note is told of a root that cannot be read.
// The result says a limit left folders out.
func walkRoots(roots []string, maxDirs int, note func(root string, err error), visit func(dir string) (enter, more bool)) (truncated bool) {
	level, isRoot := initWalkRoots(roots, note)
	totalQueued := len(level)
	for len(level) > 0 {
		var nextLevel []walkItem
		for start := 0; start < len(level); start += walkBatchSize {
			batch := level[start:min(start+walkBatchSize, len(level))]
			var toScan []walkItem
			stopped := false
			for _, it := range batch {
				enter, more := visit(it.dir)
				if !more {
					stopped = true
					break
				}
				if !enter || it.depth >= MaxScanDepth {
					continue
				}
				if truncated && totalQueued >= maxDirs && it.root == "" {
					continue
				}
				toScan = append(toScan, it)
			}
			results := scanDirsBatch(toScan)
			for i, it := range toScan {
				r := results[i]
				if r.err != nil {
					if it.root != "" {
						note(it.root, r.err)
					}
					continue
				}
				truncated = truncated || r.cut
				for _, n := range r.names {
					p := filepath.Join(it.dir, n)
					if isRoot[p] {
						continue // queued already, from the top, so it is looked into at least as deep
					}
					if totalQueued >= maxDirs {
						truncated = true
						break
					}
					totalQueued++
					if !stopped {
						nextLevel = append(nextLevel, walkItem{dir: p, depth: it.depth + 1})
					}
				}
			}
			if stopped {
				return truncated
			}
		}
		level = nextLevel
	}
	return truncated
}

// scanFolders is the folders in dir a scan enters, sorted, at most limit of them (cut says there were more).
// It lists in pieces and keeps only those names, so a folder of a million files costs no memory.
func scanFolders(dir string, limit int) (names []string, cut bool, err error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	for {
		ents, err := f.ReadDir(1024)
		for _, e := range ents {
			// DirEntry.Type does not follow links: a symlink is never a directory here.
			if n := e.Name(); e.IsDir() && !scanSkipped(n) {
				names = append(names, n)
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, false, err
		}
	}
	slices.Sort(names)
	if len(names) > limit {
		return names[:limit], true, nil
	}
	return names, false, nil
}

func shortErr(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return err.Error()
}

// nameProjects sorts by directory and gives each a short unique name: the folder name, with the parent
// folder in brackets when two share one, and a number when even that clashes.
func nameProjects(ps []Project) []Project {
	sort.Slice(ps, func(i, j int) bool { return ps[i].Dir < ps[j].Dir })
	count := map[string]int{}
	for _, p := range ps {
		count[Sanitize(filepath.Base(p.Dir))]++
	}
	used := map[string]int{}
	for i, p := range ps {
		n := Sanitize(filepath.Base(p.Dir))
		if count[n] > 1 {
			n = fmt.Sprintf("%s (%s)", n, Sanitize(filepath.Base(filepath.Dir(p.Dir))))
		}
		if used[n]++; used[n] > 1 {
			n = fmt.Sprintf("%s #%d", n, used[n])
		}
		ps[i].Name = n
	}
	return ps
}

// ProjectRead is one project's snapshot, or why there is none.
type ProjectRead struct {
	Project  Project
	Snapshot TaskSnapshot
	Err      error
}

// ReadProjects reads every project with at most ProjectReaders at once. A project that fails is its own
// error in the result; the others are still read. The result is in the order of projects.
func ReadProjects(ctx context.Context, projects []Project, source func(Project) TaskSource) []ProjectRead {
	return ReadProjectsCached(ctx, projects, source, nil, nil)
}

// QualifiedID is how a task is named in the global view: ids repeat across trackers, so the project
// name goes in front.
func QualifiedID(project, id string) string { return project + ":" + id }

// SplitQualifiedID is QualifiedID the other way. A task id never holds a colon (TaskIDRE), so the last colon ends
// the project name, which may itself hold one. ok is false for a bare id and for anything that is not a task id.
func SplitQualifiedID(s string) (project, id string, ok bool) {
	i := strings.LastIndexByte(s, ':')
	if i <= 0 || !TaskIDRE.MatchString(s[i+1:]) {
		return "", "", false
	}
	return s[:i], s[i+1:], true
}

// projectNotSetUp is a project whose tracker files are here but whose database was never created on this machine (a clone, a
// linked git worktree): nothing is wrong with it, it is just not set up, so it is no warning. `abacus workspaces
// --unreadable` still lists it, with the one command that sets it up.
func projectNotSetUp(r ProjectRead) bool {
	return r.Err != nil && DiagnoseTracker(r.Project.Dir, nil).NoDatabase()
}

// SplitFailure is the one place that sorts a failed project read: failed is "name: why" for a project that really
// could not be read, notSetUp the same for one that is only not set up on this machine (no database), and neither
// for a project that read fine or was cut off by the time limit. Every count of unreadable projects (doctor, status,
// the task lists, the overview) goes through it, so none can disagree.
func SplitFailure(p Project, err error) (failed, notSetUp string) {
	if err == nil || errors.Is(err, ErrNotRead) {
		return "", ""
	}
	line := p.Name + ": " + Sanitize(err.Error())
	if DiagnoseTracker(p.Dir, nil).NoDatabase() {
		return "", line
	}
	return line, ""
}

// UnreadableOutcomes sorts the outcomes (project, error) of a read of every project with SplitFailure.
func UnreadableOutcomes(n int, at func(i int) (Project, error)) (failed, notSetUp []string) {
	for i := 0; i < n; i++ {
		p, err := at(i)
		f, ns := SplitFailure(p, err)
		if f != "" {
			failed = append(failed, f)
		}
		if ns != "" {
			notSetUp = append(notSetUp, ns)
		}
	}
	return failed, notSetUp
}

// Unreadable is "name: why" for each project that could not be read (not the ones the time limit cut off, and not
// the ones that are only not set up: see NotSetUp).
func Unreadable(reads []ProjectRead) []string {
	f, _ := UnreadableOutcomes(len(reads), func(i int) (Project, error) { return reads[i].Project, reads[i].Err })
	return f
}

// NotSetUp is "name: why" for each project whose tracker files are here without a database on this machine.
func NotSetUp(reads []ProjectRead) []string {
	_, ns := UnreadableOutcomes(len(reads), func(i int) (Project, error) { return reads[i].Project, reads[i].Err })
	return ns
}

// maxFailureWarnings is how many unreadable projects MergeProjects names one by one; more are one line.
const maxFailureWarnings = 3

// MergeProjects is the union of the successful reads as one snapshot: every id and every dependency target
// is qualified with its project (a dependency never crosses trackers), and each issue carries its Workspace,
// so the usual list, board and tree code works on it unchanged. Warnings name the projects that failed.
func MergeProjects(reads []ProjectRead) TaskSnapshot {
	var snap TaskSnapshot
	snap.Tracker = "all workspaces"
	snap.Root = "all workspaces" // not a directory: the key per-tracker state (tree folds) is kept under for the whole
	late := 0
	total := 0
	totalDeps := 0
	failedCount := 0
	var notSetUp []bool
	for i := range reads {
		r := &reads[i]
		if r.Err == nil {
			total += len(r.Snapshot.Issues)
			for j := range r.Snapshot.Issues {
				totalDeps += len(r.Snapshot.Issues[j].Deps)
			}
			continue
		}
		if errors.Is(r.Err, ErrNotRead) {
			continue
		}
		if DiagnoseTracker(r.Project.Dir, nil).NoDatabase() {
			if notSetUp == nil {
				notSetUp = make([]bool, len(reads))
			}
			notSetUp[i] = true
		} else {
			failedCount++
		}
	}
	if total > 0 {
		snap.Issues = make([]TaskIssue, 0, total)
	}
	var depSlab []TaskDep
	if totalDeps > 0 {
		depSlab = make([]TaskDep, totalDeps)
	}
	depOff := 0
	for i := range reads {
		r := &reads[i]
		name := r.Project.Name
		if errors.Is(r.Err, ErrNotRead) { // counted once below, not one warning each
			late++
			snap.Unread = append(snap.Unread, name)
			continue
		}
		if notSetUp != nil && notSetUp[i] {
			continue
		}
		if r.Err != nil {
			snap.Unread = append(snap.Unread, name)
			if failedCount <= maxFailureWarnings {
				snap.Warnings = append(snap.Warnings, fmt.Sprintf("%s: %s", name, Sanitize(r.Err.Error())))
			}
			continue
		}
		if r.Snapshot.ReadAt.After(snap.ReadAt) {
			snap.ReadAt = r.Snapshot.ReadAt
		}
		prefix := name + ":"
		for _, w := range r.Snapshot.Warnings {
			snap.Warnings = append(snap.Warnings, prefix+" "+w)
		}
		snap.DepsUnknown = snap.DepsUnknown || r.Snapshot.DepsUnknown
		for j := range r.Snapshot.Issues {
			it := r.Snapshot.Issues[j]
			it.Workspace = name
			it.ID = prefix + it.ID
			if n := len(it.Deps); n > 0 {
				deps := depSlab[depOff : depOff+n : depOff+n]
				depOff += n
				for k, d := range it.Deps {
					d.DependsOn = prefix + d.DependsOn
					deps[k] = d
				}
				it.Deps = deps
			} else {
				it.Deps = make([]TaskDep, 0)
			}
			snap.Issues = append(snap.Issues, it)
		}
	}
	if failedCount > maxFailureWarnings { // a tree of broken folders is one line, not one per folder
		snap.Warnings = append(snap.Warnings, fmt.Sprintf("%d workspaces could not be read: abacus workspaces --unreadable lists them", failedCount))
	}
	if late > 0 {
		snap.Warnings = append(snap.Warnings, fmt.Sprintf("%d workspaces not read yet (time limit); the rest is read on the next refresh", late))
	}
	return snap
}

// sharedTrackerDir is the folder whose tracker dir really reads. A linked git worktree that holds no data of
// its own (.beads/embeddeddolt is missing) reads its main checkout's tracker, so listing every worktree would
// read, and count, the same tasks once per worktree. The link is trusted only when the main checkout's git
// metadata names this worktree back, so a cloned repository cannot point the scan at another folder.
func sharedTrackerDir(dir string) string {
	if isDir(filepath.Join(dir, ".beads", "embeddeddolt")) {
		return dir
	}
	b, err := os.ReadFile(filepath.Join(dir, ".git")) // a file only in a linked worktree
	if err != nil || len(b) > 4096 {
		return dir
	}
	gitdir, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir: ")
	if !ok {
		return dir
	}
	gitdir = absFrom(dir, gitdir)
	common := filepath.Dir(filepath.Dir(gitdir)) // <main>/.git/worktrees/<name> -> <main>/.git
	if filepath.Base(filepath.Dir(gitdir)) != "worktrees" || filepath.Base(common) != ".git" {
		return dir
	}
	back, err := os.ReadFile(filepath.Join(gitdir, "gitdir")) // git's own record of where the worktree lives
	if err != nil || len(back) > 4096 || !samePath(absFrom(gitdir, strings.TrimSpace(string(back))), filepath.Join(dir, ".git")) {
		return dir
	}
	if main := filepath.Dir(common); HasOwnTracker(main) {
		if real, err := filepath.EvalSymlinks(main); err == nil {
			return real // the scan names folders by their real path
		}
		return main
	}
	return dir
}

// absFrom is p, taken from dir when it is relative (git writes either kind: worktree.useRelativePaths).
func absFrom(dir, p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(dir, p)
}
