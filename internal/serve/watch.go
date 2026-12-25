package serve

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/taskview"
)

// subscribe is subscribe and unsubscribe: the topics to start or stop watching. A notification says that
// something changed and at most which ids, never the data, so a missed one costs one refetch. At most one watcher per topic
// runs, whatever the client asks, and each stops with the server.
func (e *Engine) subscribe(on bool) handler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var p struct {
			Topics []string `json:"topics"`
		}
		if err := decodeParams(raw, &p); err != nil {
			return nil, err
		}
		if len(p.Topics) == 0 || len(p.Topics) > len(topics) {
			return nil, usageErr("topics is a list of: %s", strings.Join(topics, ", "))
		}
		for _, t := range p.Topics {
			if !slices.Contains(topics, t) {
				return nil, usageErr("unknown topic %q (%s)", core.Sanitize(t), strings.Join(topics, ", "))
			}
		}
		out := core.ServeSubscribed{Active: []string{}}
		e.wmu.Lock()
		defer e.wmu.Unlock()
		for _, t := range p.Topics {
			if !on {
				if cancel := e.subs[t]; cancel != nil {
					cancel()
					delete(e.subs, t)
				}
				continue
			}
			if e.subs[t] != nil {
				continue
			}
			var need []core.DomainID
			if t == "tasks" {
				need = []core.DomainID{core.DomainTasks}
			}
			pr := core.ResolveProviders(e.entries(ctx, need...))
			wctx, cancel := context.WithCancel(e.root)
			switch {
			case t == "tasks" && (pr.Fingerprint != nil || pr.Source != nil):
				based := make(chan struct{})
				ready := sync.OnceFunc(func() { close(based) })
				go e.guard("tasks", func() { defer ready(); e.watchTasks(wctx, pr, ready) })
				select { // only for the cheap fingerprint: subscribe never waits for a tracker read
				case <-based:
				case <-ctx.Done():
				}
			case t == "workspace" && pr.Watcher != nil:
				w := pr.Watcher
				go e.guard("workspace", func() {
					w.Watch(wctx, func() { e.notify(core.ServeNotice{Topic: "workspace", Reason: "events"}) })
				})
			case t == "agents":
				go e.guard("agents", func() { e.watchAgents(wctx) })
			default:
				cancel()
				if out.Unavailable == nil {
					out.Unavailable = map[string]string{}
				}
				out.Unavailable[t] = "no provider for this topic is connected"
				continue
			}
			e.subs[t] = cancel
		}
		for _, t := range topics {
			if e.subs[t] != nil {
				out.Active = append(out.Active, t)
			}
		}
		return out, nil
	}
}

// watchTasks is the TUI's live refresh without the screen: a cheap fingerprint check on the poller's
// rhythm (one at a time, a longer wait after a slow or failed check), and a notification when it moved.
// When the tracker can be read whole, the notification also names the tasks that were added, changed or
// removed (the tracker is read once per change, as the TUI's refresh does, and compared with the last
// read); when it cannot, or a read fails, the notification says "full" and the client refetches
// everything. A tracker with no cheap fingerprint is read in full on a slow rhythm and compared by task.
//
// ready is called as soon as the cheap fingerprint is taken, before any tracker is read: a change after it
// moves the fingerprint. A baseline that can only be had by reading may already hold a change the client's
// first read did not, so once it is taken a client that has read is told to refetch.
//
// The all-projects view is watched by its projects' fingerprints alone: nothing is read and a change is "full".
func (e *Engine) watchTasks(ctx context.Context, pr core.Providers, ready func()) {
	poll := taskview.NewPoller(e.cfg.PollBase, e.cfg.PollMax, e.cfg.PollSlow)
	var last string             // the fingerprint the client has been told about
	var snap *core.TaskSnapshot // the tracker as the client was last told about it
	fails, degraded := 0, false
	noFP := pr.Fingerprint == nil
	all := false // the fingerprint is every project's: no tracker is read to watch them
	var fingerprint func(context.Context) (string, error)
	if !noFP {
		fingerprint = pr.Fingerprint.Fingerprint
	}
	// read is the tracker whole, or nil when it cannot be read; big says it holds more than maxWatchTasks
	// tasks, too many to keep and compare by id (the watcher then compares a digest and says "full").
	notConnected := false // the last read failed only because no tracker is selected: nothing to degrade
	read := func() (cur *core.TaskSnapshot, big bool) {
		if pr.Source == nil {
			return nil, false
		}
		rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		gen := e.memo.generation()
		got, err := pr.Source.Snapshot(rctx)
		var nc *core.NotConnectedError
		_, needsSetup := core.AsNeedsSetup(err)
		notConnected = errors.As(err, &nc) || needsSetup
		if err != nil {
			return nil, false
		}
		e.memo.put("this", got, gen) // the client's refetch after the notice can reuse this read (max_age_ms)
		return &got, len(got.Issues) > maxWatchTasks
	}
	var lastSnapFP string // a tracker too big to keep: the digest of it the client was told about
	keep := func() *core.TaskSnapshot {
		if all {
			return nil
		}
		cur, big := read()
		if big {
			return nil
		}
		return cur
	}
	// late is the notice for a baseline taken after the client may have read; false when it could not be queued.
	late := func() bool {
		return !e.readTasks.Load() || e.notify(core.ServeNotice{Topic: "tasks", Reason: "baseline"})
	}
	// The fingerprint is taken now, at subscribe time, so a change in the first poll interval is reported.
	if pf, ok := pr.Fingerprint.(projectsFingerprinter); ok {
		cctx, cancel := context.WithTimeout(ctx, e.cfg.PollSlow)
		fp, err := pf.ProjectsFingerprint(cctx)
		cancel()
		if err == nil {
			all, last, fingerprint = true, fp, pf.ProjectsFingerprint
			poll.Base, poll.Max = e.cfg.SlowBase, 2*e.cfg.SlowBase
		}
	}
	if !noFP && !all {
		cctx, cancel := context.WithTimeout(ctx, e.cfg.PollSlow)
		fp, err := fingerprint(cctx)
		cancel()
		switch {
		case errors.Is(err, core.ErrNoFingerprint):
			noFP = true
			poll.Base, poll.Max = e.cfg.SlowBase, 2*e.cfg.SlowBase
		case err == nil:
			last = fp
		}
	}
	ready()
	switch {
	case noFP:
		if cur, big := read(); cur != nil && late() {
			if big {
				lastSnapFP = snapshotFingerprint(*cur)
			} else {
				snap = cur
			}
		}
	case last != "" && !all:
		// The tasks to diff by id. A read the tracker moved under is no baseline: that change is then "full".
		cur := keep()
		cctx, cancel := context.WithTimeout(ctx, e.cfg.PollSlow)
		if fp, err := fingerprint(cctx); err == nil && fp == last {
			snap = cur
		}
		cancel()
	}
	for {
		timer := time.NewTimer(poll.Wait())
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		start := time.Now()
		if !poll.Start(start) {
			continue
		}
		ok := true
		if !noFP {
			cctx, cancel := context.WithTimeout(ctx, e.cfg.PollSlow)
			fp, err := fingerprint(cctx)
			cancel()
			switch {
			case errors.Is(err, core.ErrNoFingerprint):
				noFP = true
				poll.Base, poll.Max = e.cfg.SlowBase, 2*e.cfg.SlowBase
			case err != nil:
				ok = false
			case fp == "": // nothing readable this time: not a change, not a failure
			case last == "": // the first look is the baseline
				if late() {
					last, snap = fp, keep()
				}
			case taskview.Changed(last, fp):
				n := core.ServeNotice{Topic: "tasks", Reason: "fingerprint", Kind: "full", Fingerprint: fp}
				cur := keep()
				if cur != nil && snap != nil {
					if d := taskview.Diff(*snap, *cur); !d.Empty() {
						if ids, ok := changedIDs(d); ok {
							n.Kind, n.ChangedIDs = "ids", ids
						}
					}
				}
				if e.notify(n) {
					last, snap = fp, cur
				}
			}
		}
		if noFP && pr.Source != nil {
			cur, big := read()
			switch {
			case cur == nil:
				ok = notConnected // no tracker yet (first run) is not a failing tracker
			case big:
				if f := snapshotFingerprint(*cur); lastSnapFP == "" {
					if late() {
						lastSnapFP = f
					}
				} else if f != lastSnapFP && e.notify(core.ServeNotice{Topic: "tasks", Reason: "snapshot", Fingerprint: f}) {
					lastSnapFP = f
				}
			case snap == nil:
				if late() {
					snap = cur
				}
			default:
				if d := taskview.Diff(*snap, *cur); !d.Empty() {
					n := core.ServeNotice{Topic: "tasks", Reason: "snapshot", Fingerprint: snapshotFingerprint(*cur)}
					if ids, fits := changedIDs(d); fits {
						n.Kind, n.ChangedIDs = "ids", ids
					}
					if e.notify(n) {
						snap = cur
					}
				}
			}
		}
		poll.Done(time.Now(), time.Since(start), ok)
		if ok {
			fails, degraded = 0, false
		} else if fails++; fails >= 3 && !degraded {
			degraded = true
			e.notify(core.ServeNotice{Topic: "engine", Reason: "the tracker could not be checked"})
		}
		if ctx.Err() != nil {
			return
		}
	}
}

// projectsFingerprinter is a tracker module that can tell, with no read, whether any project of the all-projects
// view changed; it answers core.ErrNoFingerprint when a tracker is selected or one can only be checked by reading.
type projectsFingerprinter interface {
	ProjectsFingerprint(context.Context) (string, error)
}

// maxWatchTasks bounds the tracker the tasks watcher keeps and compares by task (two copies are held at a
// diff): a bigger one is watched by its digest alone and every change is "full".
const maxWatchTasks = 5000

// changedIDs is every task a change touched (added, changed or removed), sorted; false when there are more
// than a notification can list, in which case none are collected.
func changedIDs(d taskview.Change) ([]string, bool) {
	if len(d.Added)+len(d.Changed)+len(d.Removed) > maxNoticeIDs {
		return nil, false
	}
	ids := append(d.Touched(), d.Removed...)
	slices.Sort(ids)
	return ids, true
}

// snapshotFingerprint is an opaque token of a whole snapshot, for a tracker with no cheap fingerprint.
func snapshotFingerprint(s core.TaskSnapshot) string {
	lines := make([]string, len(s.Issues))
	for i, is := range s.Issues {
		lines[i] = is.ID + "\x00" + taskview.IssueHash(is)
	}
	return digestLines(lines)
}

func digestLines(lines []string) string {
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:16])
}

// watchAgents polls the agents on the slow rhythm (there is no cheap change signal for them) and notifies
// when an agent appears, goes, or changes state, task, branch or model. Volatile figures (tokens, last
// activity) are left out of the comparison, so a busy agent is not a change at every look. The first look
// is the baseline; it is taken after subscribe has answered, so a client that has read by then is told to refetch.
func (e *Engine) watchAgents(ctx context.Context) {
	var last map[string]string
	for first := true; ; first = false {
		if !first { // the baseline is taken at once, at subscribe time; the polls follow
			timer := time.NewTimer(e.cfg.SlowBase)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
		rep, err := e.agentsReport(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			continue
		}
		if len(rep.Notes) > 0 || rep.State != core.Connected { // a feed failed or timed out: its agents are missing, not gone
			continue
		}
		cur := make(map[string]string, len(rep.Agents))
		lines := make([]string, 0, len(rep.Agents))
		for _, a := range rep.Agents {
			v := strings.Join([]string{a.Harness, string(a.State), a.Task, a.Repo, a.Branch, a.Model, a.SessionID}, "\x00")
			cur[a.ID] = v
			lines = append(lines, a.ID+"\x00"+v)
		}
		if last == nil {
			if !e.readAgents.Load() || e.notify(core.ServeNotice{Topic: "agents", Reason: "baseline"}) {
				last = cur
			}
			continue
		}
		var ids []string
		for id, v := range cur {
			if w, had := last[id]; !had || w != v {
				ids = append(ids, id)
			}
		}
		for id := range last {
			if _, still := cur[id]; !still {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			continue
		}
		slices.Sort(ids)
		if e.notify(core.ServeNotice{Topic: "agents", Reason: "poll", Kind: "ids", Fingerprint: digestLines(lines), ChangedIDs: ids}) {
			last = cur
		}
	}
}

// guard runs a watcher so that a provider's panic ends that watcher, not the process (which may be
// in the middle of a write): the client is told with engine.degraded and may subscribe again.
func (e *Engine) guard(topic string, run func()) {
	defer func() {
		if r := recover(); r != nil {
			e.wmu.Lock()
			if cancel := e.subs[topic]; cancel != nil {
				cancel()
				delete(e.subs, topic)
			}
			e.wmu.Unlock()
			e.notify(core.ServeNotice{Topic: "engine", Reason: "the " + topic + " watcher stopped after a provider failed; subscribe again"})
		}
	}()
	run()
}
