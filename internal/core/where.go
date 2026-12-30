package core

import (
	"os"
	"path/filepath"
)

// WhereEntry is one thing abacus reads or writes.
type WhereEntry struct {
	Path   string `json:"path"`
	What   string `json:"what"`
	Access string `json:"access"` // read, write or read-write
	When   string `json:"when"`   // the only time it is written (or read)
	Exists bool   `json:"exists"`
}

// WhereReport lists everything abacus reads and writes, and what it never touches.
type WhereReport struct {
	SchemaVersion int          `json:"schema_version"`
	Home          HomeInfo     `json:"home"`
	Entries       []WhereEntry `json:"entries"`
	Never         []string     `json:"never"`
}

// WhereNever is what abacus does not touch.
var WhereNever = []string{
	"your repositories: abacus finds the trackers you point it at and never creates one, and changes a tracker only when you confirm a task change",
	"shell startup files (.zshrc, .bashrc, ...) and your PATH",
	"anything outside the paths above; and no background process or network port is started, unless you run `abacus up`, which listens on a port until you stop it",
}

// Where builds the report from the resolved app home and the settings.
func Where(cfg Config) (WhereReport, error) {
	h, err := ResolveHome()
	if err != nil {
		return WhereReport{}, err
	}
	rep := WhereReport{SchemaVersion: 1, Home: h, Never: WhereNever}
	add := func(path, what, access, when string) {
		if path == "" {
			return
		}
		_, err := os.Stat(path)
		rep.Entries = append(rep.Entries, WhereEntry{Path: path, What: what, Access: access, When: when, Exists: err == nil})
	}
	if p, err := DefaultConfigPath(); err == nil {
		add(p, "your settings", "read-write", "`config set`, or setup when you confirm a step")
	}
	add(filepath.Join(ProjectConfigDir, "config.json")+" (beside a tracker)", "per-project settings", "read", "only by `config set --project` run in that project")
	if p, err := DefaultDeclarativeConfigPath(); err == nil {
		add(p, "task sources, hosts and probes (or the file --config or ABACUS_CONFIG names)", "read-write", "written only by `abacus init`; read at start, and by `up`, `probe`, `doctor` and `config validate`")
		// The same folder as probes.DefaultDropinsDir, which core cannot import; a test keeps the two equal.
		add(filepath.Join(filepath.Dir(p), "probes.d"), "your own probe scripts: the executable files in it are run, with your rights and environment", "read", "run only by `abacus up`, to answer a request, and by `abacus probe test` or `probe render`; `doctor` only lists them; never written by abacus")
	}
	if p, err := DefaultSavedFiltersPath(); err == nil {
		add(p, "saved task filters", "read-write", "when you save or delete a filter")
	}
	if p, err := DefaultLambeConfigPath(); err == nil {
		add(p, "starter supervisor config", "read-write", "setup's Queues step, when you confirm it")
	}
	if p, err := DefaultAuditPath(); err == nil {
		add(p, "audit log of every change abacus made", "write", "after each confirmed change (append only)")
	}
	if p, err := DefaultRecentTrackersPath(); err == nil {
		add(p, "recently used trackers", "read-write", "when you switch or open a tracker")
	}
	if p, err := SnapshotCacheDir(); err == nil {
		add(p, "what the all-workspaces view last read from each tracker (off with ABACUS_SNAPSHOT_CACHE=0; safe to delete)", "read-write", "when the all-workspaces view reads a tracker that changed")
	}
	if p, err := DefaultTreeStatePath(); err == nil {
		add(p, "which task rows are expanded", "read-write", "when you expand or collapse")
	}
	if p, err := DefaultSearchHistoryPath(); err == nil {
		add(p, "search history (off with search_history=false)", "read-write", "when you search")
	}
	if p, err := ToolsDir(); err == nil {
		add(p, "the built-in tools, unpacked from this program", "write", "the first time a tool is needed; kept between versions")
	}
	if p, err := DefaultWorkspaceDir(); err == nil && HasOwnTracker(p) {
		add(p, "a fleet workspace tracker made by an earlier version; still read, never created now", "read-write", "only when you change a task in it")
	}
	for _, r := range cfg.Roots {
		add(r, "a folder scanned for project trackers (the roots setting)", "read", "when the all-workspaces view refreshes; nothing is written")
	}
	if len(cfg.Roots) > 0 {
		// The projects found under the roots: each one's tracker and the Queues and Leases files beside it
		// are only read. Capped so the list stays readable.
		const maxShown = 20
		d := DiscoverProjects(cfg.Roots, nil)
		for i, p := range d.Projects {
			if i == maxShown {
				break
			}
			add(filepath.Join(p.Dir, ".beads"), "project "+p.Name+": its tracker", "read", "changed only by a task change you confirm, in this project")
			add(p.LambeConfig, "project "+p.Name+": its Queues config", "read", "never written by abacus")
			add(p.LeaseConfig, "project "+p.Name+": its Leases config", "read", "never written by abacus")
		}
		if len(d.Projects) > maxShown {
			rep.Entries = append(rep.Entries, WhereEntry{Path: "...", What: "more projects: `abacus workspaces` lists all of them", Access: "read", When: "-"})
		}
	}
	return rep, nil
}
