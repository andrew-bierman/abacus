package serve

import (
	"context"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// A task of the All workspaces list is named PROJECT:id. Every call that takes a task id accepts that form: the
// project's own tracker is found by name in the scan, and the bare id is read or written there and nowhere else.
// A project that cannot be found or read is refused with the reason, never answered from another tracker.

// projEntries is one project's detected providers, kept for EntryTTL like the engine's own.
type projEntries struct {
	pr core.Providers
	at time.Time
}

// route returns the providers an id belongs to and the id as that tracker knows it. A bare id is the engine's own
// tracker, as before. proj is the project's name ("" for a bare id).
func (e *Engine) route(ctx context.Context, id string) (pr core.Providers, bare, proj string, err error) {
	name, bare, qualified := core.SplitQualifiedID(id)
	if !qualified {
		return core.ResolveProviders(e.entries(ctx)), id, "", nil
	}
	pp, err := e.projectProviders(ctx, name)
	return pp, bare, name, err
}

// findProject is the project of that name in the scan, with the source that reads it.
func (e *Engine) findProject(ctx context.Context, name string) (core.Project, core.ProjectSource, error) {
	ps := core.ResolveProviders(e.entries(ctx)).Projects
	if ps == nil {
		return core.Project{}, nil, failErr(core.CodeNotConnected, "tasks: not connected. %s", core.HowToConnectFor(core.DomainTasks))
	}
	disc, err := e.scan(ps, false)
	if err != nil {
		return core.Project{}, nil, err
	}
	for _, p := range disc.Projects {
		if p.Name == name {
			if !e.cfg.Demo {
				if _, err := core.ValidateTrackerDir(p.Dir); err != nil {
					return core.Project{}, nil, failErr(core.CodeRefused, "project %q cannot be used: %s", core.Sanitize(name), core.Sanitize(err.Error()))
				}
			}
			if d := core.DiagnoseTracker(p.Dir, nil); d.NoDatabase() {
				return core.Project{}, nil, failErr(core.CodeRefused, "%s cannot be opened: %s. To set it up, run: %s", core.Sanitize(name), d.Reason, d.Suggest)
			}
			return p, ps, nil
		}
	}
	return core.Project{}, nil, failErr(core.CodeNotFound, "no project %q among the workspaces (it may have moved or been excluded); refresh the list", core.Sanitize(truncate(name, 80)))
}

// projectProviders is the project's own tracker for a write or a history read.
func (e *Engine) projectProviders(ctx context.Context, name string) (core.Providers, error) {
	if e.cfg.BuildFor == nil {
		return core.Providers{}, usageErr("this server cannot reach the tracker of project %q", core.Sanitize(truncate(name, 80)))
	}
	proj, _, err := e.findProject(ctx, name)
	if err != nil {
		return core.Providers{}, err
	}
	e.pmu.Lock()
	if c, ok := e.projs[proj.Dir]; ok && time.Since(c.at) < e.cfg.EntryTTL {
		e.pmu.Unlock()
		return c.pr, nil
	}
	e.pmu.Unlock()
	pr := core.ResolveProviders(e.cfg.BuildFor(proj.Dir).Detect(ctx))
	if ctx.Err() == nil {
		e.pmu.Lock()
		if e.projs == nil {
			e.projs = map[string]projEntries{}
		}
		e.projs[proj.Dir] = projEntries{pr: pr, at: time.Now()}
		e.pmu.Unlock()
	}
	return pr, nil
}

// projectSnapshot is one project's tasks with every id qualified, the text whole: what a detail and a graph of a task
// of the All workspaces list are built from. Only that project is read, and not at all while the copy the list's
// read kept on disk still matches the tracker's fingerprint.
func (e *Engine) projectSnapshot(ctx context.Context, name string) (core.TaskSnapshot, error) {
	proj, ps, err := e.findProject(ctx, name)
	if err != nil {
		return core.TaskSnapshot{}, err
	}
	snap, err := snapshotKept(ctx, e.diskStore(), proj, ps.SourceFor(proj))
	if err != nil {
		return snap, fromErr(core.ExplainRead(proj, err))
	}
	return core.MergeProjects([]core.ProjectRead{{Project: proj, Snapshot: snap}}), nil
}

// snapshotKept is src's snapshot, from store when one was kept at the tracker's current fingerprint. A tracker with
// no fingerprint (server mode), or no store, is read every time. The fingerprint is taken before the read, so a
// write during it makes the kept copy a miss next time.
func snapshotKept(ctx context.Context, store core.SnapshotStore, proj core.Project, src core.TaskSource) (core.TaskSnapshot, error) {
	fp := ""
	if f, ok := src.(core.TaskFingerprinter); ok && store != nil {
		fp, _ = f.Fingerprint(ctx) // on an error fp stays "", which the store never matches or keeps
		if s, ok := store.Load(proj.Dir, fp); ok && fp != "" && !s.Slimmed {
			s.Tracker = proj.Name
			return s, nil
		}
	}
	snap, err := src.Snapshot(ctx)
	if err == nil && fp != "" {
		store.Save(proj.Dir, fp, snap)
	}
	return snap, err
}
