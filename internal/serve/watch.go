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
		// The providers are looked up before wmu is taken, so a slow detection holds up no other subscribe or
		// unsubscribe, and only for a moment: a topic whose tools are not ready is watched as soon as they are.
		var pr core.Providers
		var en []core.Entry
		if on && slices.ContainsFunc(p.Topics, func(t string) bool { return t != "agents" }) {
			gctx, cancel := context.WithTimeout(ctx, subscribeGrace)
			en = e.entries(gctx)
			cancel()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			pr = core.ResolveProviders(en)
		}
		out := core.ServeSubscribed{Active: []string{}}
		var based []chan struct{}
		e.wmu.Lock()
		for _, t := range p.Topics {
			if !on {
				if w := e.subs[t]; w != nil {
					w.cancel()
					delete(e.subs, t)
				}
				continue
			}
			if w := e.subs[t]; w != nil {
				if w.based != nil { // another subscribe started it: its fingerprint may not be taken yet
					based = append(based, w.based)
				}
				continue
			}
			wctx, cancel := context.WithCancel(e.root)
			w := &watch{cancel: cancel}
			switch {
			case t == "agents":
				go e.guard(t, w, func() { e.watchAgents(wctx) })
			case provided(t, pr):
				ch := make(chan struct{})
				based, w.based = append(based, ch), ch
				ready := sync.OnceFunc(func() { close(ch) })
				go e.guard(t, w, func() { defer ready(); e.watchTopic(wctx, t, pr, ready) })
			case preparingTopic(en, t):
				go e.guard(t, w, func() { e.watchWhenReady(wctx, t, w) })
			default:
				cancel()
				if out.Unavailable == nil {
					out.Unavailable = map[string]string{}
				}
				out.Unavailable[t] = "no provider for this topic is connected"
				continue
			}
			e.subs[t] = w
		}
		for _, t := range topics {
			if e.subs[t] != nil {
				out.Active = append(out.Active, t)
			}
		}
		e.wmu.Unlock()
		for _, ch := range based { // only for the cheap fingerprint: subscribe never waits for a tracker read
			select {
			case <-ch:
			case <-ctx.Done():
			}
		}
		return out, nil
	}
}

// watch is one running watcher. Its address is its identity: one that ends late must not take down the watcher that
// replaced it on the same topic.
type watch struct {
	cancel context.CancelFunc
	based  chan struct{} // closed once the cheap fingerprint is taken; nil for a watcher subscribe does not wait for
}

// drop ends w and frees its topic, unless the topic is another watcher's by now.
func (e *Engine) drop(topic string, w *watch) {
	w.cancel()
	e.wmu.Lock()
	defer e.wmu.Unlock()
	if e.subs[topic] == w {
		delete(e.subs, topic)
	}
}

// subscribeGrace is how long subscribe waits for the tools before it answers and leaves the rest to
// watchWhenReady (a var so tests can shorten it).
var subscribeGrace = 2 * time.Second

func provided(topic string, pr core.Providers) bool {
	if topic == "tasks" {
		return pr.Fingerprint != nil || pr.Source != nil
	}
	return pr.Watcher != nil
}

// preparingTopic reports whether a tool that could provide topic has not answered yet.
func preparingTopic(en []core.Entry, topic string) bool {
	if topic == "tasks" {
		return core.PreparingFor(en, core.DomainTasks)
	}
	return slices.ContainsFunc(en, func(x core.Entry) bool {
		_, ok := x.Module.(core.WorkspaceWatcher)
		return ok && x.Detection.State == core.Preparing
	})
}

func (e *Engine) watchTopic(ctx context.Context, topic string, pr core.Providers, ready func()) {
	if topic == "tasks" {
		e.watchTasks(ctx, pr, ready)
		return
	}
	ready()
	pr.Watcher.Watch(ctx, func() { e.tell(ctx, core.ServeNotice{Topic: "workspace", Reason: "events"}) })
}

// tell is notify for a notice that nothing would raise again: while the queue is full it tries again, until ctx ends.
func (e *Engine) tell(ctx context.Context, n core.ServeNotice) {
	for !e.notify(n) {
		if !sleep(ctx, e.cfg.PollBase) {
			return
		}
	}
}

// watchWhenReady is the watcher of a topic whose tools were still being unpacked or checked when the client
// subscribed (a first run): it waits for them, then watches as if it had been subscribed to now. What the client read
// meanwhile may be older than the watch, so it is told to read again once. When the tools turn out to provide
// nothing, the topic is dropped and the client is told so.
func (e *Engine) watchWhenReady(ctx context.Context, topic string, w *watch) {
	select {
	case <-e.prepCh:
	case <-ctx.Done():
		return
	}
	var pr core.Providers
	for {
		var en []core.Entry
		if topic == "tasks" {
			en = e.entries(ctx, core.DomainTasks)
		} else {
			en = e.entries(ctx)
		}
		if ctx.Err() != nil {
			return
		}
		if pr = core.ResolveProviders(en); provided(topic, pr) {
			break
		}
		if !preparingTopic(en, topic) {
			e.drop(topic, w)
			e.tell(e.lifetime(), core.ServeNotice{Topic: "engine", Reason: toolsReady + ": nothing provides the " + topic + " topic, so it is not watched"})
			return
		}
		if !sleep(ctx, e.cfg.PollBase) {
			return
		}
	}
	e.watchTopic(ctx, topic, pr, func() {
		e.tell(ctx, core.ServeNotice{Topic: topic, Reason: "baseline"})
	})
}

// sleep waits for d, and reports false when ctx ended first.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// unreadSet is the projects the last merged read could not read.
type unreadSet struct {
	mu    sync.Mutex
	names []string
}

func (u *unreadSet) set(names []string) {
	u.mu.Lock()
	u.names = slices.Clone(names)
	u.mu.Unlock()
}

func (u *unreadSet) get() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.names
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
// The all-projects view is watched by its projects' fingerprints alone: nothing is read and a change is "full". The
// exception is a project the client's last read could not read: it can recover with no fingerprint moving, so the
// projects are read again (only that one costs anything), ever more rarely, until it does.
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
	var lastRead readMark // when the last read began
	notConnected := false // the last read failed only because no tracker is selected: nothing to degrade
	read := func() (cur *core.TaskSnapshot, big bool) {
		if pr.Source == nil {
			return nil, false
		}
		rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		mark := e.memo.begin()
		lastRead = mark
		got, err := pr.Source.Snapshot(rctx)
		var nc *core.NotConnectedError
		_, needsSetup := core.AsNeedsSetup(err)
		notConnected = errors.As(err, &nc) || needsSetup
		if err != nil || rctx.Err() != nil { // a merged read cut off part way is no error, but it is not whole
			return nil, false
		}
		e.memo.put("this", got, mark) // the client's refetch after the notice can reuse this read (max_age_ms)
		e.tasks.Store(int64(len(got.Issues)))
		return &got, len(got.Issues) > maxWatchTasks
	}
	// renew keeps that read alone, before a notice: what was kept, and any read in flight, may be from before the
	// change. A write since the read began cleared the memo too, and then the read is not kept either.
	renew := func(cur *core.TaskSnapshot) {
		mark := lastRead
		mark.gen++
		e.memo.clear()
		e.memo.put("this", *cur, mark)
	}
	var lost []string     // with no cheap fingerprint: the projects the last read could not read
	var lastSnapFP string // a tracker too big to keep: the digest of it the client was told about
	// keep is the tracker to compare the next change with. One last seen to be too big to compare is not read for it:
	// its notice is "full" whatever the read says, and would only wait for it. The client's own reads say when it is
	// small enough again.
	keep := func() *core.TaskSnapshot {
		if all || e.tasks.Load() > maxWatchTasks {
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
	pf, merged := pr.Fingerprint.(projectsFingerprinter)
	if merged {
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
		if cur, big := read(); cur != nil {
			renew(cur)
			switch {
			case !late():
			case big:
				lastSnapFP = snapshotFingerprint(*cur)
			default:
				snap, lost = cur, cur.Unread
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
	var unreadHere []string // the projects the last such retry could not read
	skip, wait := 0, 1      // the all-projects retry: polls to skip before the next one, and how many after that
	for {
		if !sleep(ctx, poll.Wait()) {
			return
		}
		if len(e.unread.get()) == 0 {
			skip, wait = 0, 1
		}
		start := time.Now()
		if !poll.Start(start) {
			continue
		}
		ok := true
		if noFP && pr.Fingerprint != nil { // a tracker that had no cheap fingerprint may have one now (a workspace was set up)
			cctx, cancel := context.WithTimeout(ctx, e.cfg.PollSlow)
			fp, err := pr.Fingerprint.Fingerprint(cctx)
			every := merged && errors.Is(err, core.ErrNoFingerprint)
			if every { // or every project has one again: a single failed look must not mean reading them all from then on
				fp, err = pf.ProjectsFingerprint(cctx)
			}
			cancel()
			switch {
			case err != nil || fp == "":
			case every:
				noFP, all, last, fingerprint = false, true, "", pf.ProjectsFingerprint
			default:
				noFP, all, last, fingerprint = false, false, "", pr.Fingerprint.Fingerprint
				poll.Base, poll.Max = e.cfg.PollBase, e.cfg.PollMax
			}
		}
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
				e.memo.clear() // the client's refetch must not be answered from before it
				if late() {
					last, snap = fp, keep()
					// as at subscribe time: a read the tracker moved under is no baseline
					cctx, cancel := context.WithTimeout(ctx, e.cfg.PollSlow)
					if now, err := fingerprint(cctx); err != nil || now != fp {
						snap = nil
					}
					cancel()
				}
			case taskview.Changed(last, fp):
				n := core.ServeNotice{Topic: "tasks", Reason: "fingerprint", Kind: "full", Fingerprint: fp}
				e.memo.clear() // what was kept, and any read in flight, may be from before the change
				cur := keep()
				if cur != nil && snap != nil {
					if ids, ok := e.changedIDs(*snap, *cur); ok && len(ids) > 0 {
						n.Kind, n.ChangedIDs = "ids", ids
					}
				}
				if e.notify(n) {
					last, snap = fp, cur
				}
			case all && len(e.unread.get()) > 0:
				if skip--; skip >= 0 {
					break
				}
				skip, wait = wait, min(2*wait, maxUnreadSkip)
				was := e.unread.get()
				rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
				mark := e.memo.begin()
				got, err := pr.Source.Snapshot(rctx)
				whole := err == nil && rctx.Err() == nil
				cancel()
				if whole && readAgain(was, unreadHere, got) {
					e.memo.clear()
					if e.notify(core.ServeNotice{Topic: "tasks", Reason: "a project can be read again", Fingerprint: fp}) {
						e.unread.set(got.Unread)
						skip, wait = 0, 1
					}
				} else if whole {
					unreadHere = got.Unread
					e.memo.put("this", got, mark)
				}
			}
		}
		if noFP && pr.Source != nil {
			cur, big := read()
			switch {
			case cur == nil:
				ok = notConnected // no tracker yet (first run) is not a failing tracker
			case big:
				snap = nil // the smaller tracker the client was told about is not what it has any more
				f := snapshotFingerprint(*cur)
				if f == lastSnapFP {
					break
				}
				renew(cur)
				if lastSnapFP == "" {
					if late() {
						lastSnapFP = f
					}
				} else if e.notify(core.ServeNotice{Topic: "tasks", Reason: "snapshot", Fingerprint: f}) {
					lastSnapFP = f
				}
			case snap == nil:
				renew(cur)
				if late() {
					snap, lost, lastSnapFP = cur, cur.Unread, ""
				}
			default:
				// a project that could not be read this time has not lost its tasks (as in tasks.since); a client that
				// read meanwhile does not have them, so it is told to read again when the project is back
				now := keepUnread(*snap, *cur)
				back := readAgain(slices.Concat(lost, e.unread.get()), lost, *cur)
				if !back && taskview.Diff(*snap, now).Empty() {
					lost = cur.Unread
					break
				}
				renew(cur)
				n := core.ServeNotice{Topic: "tasks", Reason: "snapshot", Fingerprint: snapshotFingerprint(now)}
				if back {
					n.Reason = "a project can be read again"
				} else if ids, fits := e.changedIDs(*snap, now); fits {
					n.Kind, n.ChangedIDs = "ids", ids
				}
				if e.notify(n) {
					snap, lost = &now, cur.Unread
					if back {
						e.unread.set(cur.Unread)
					}
				}
			}
		}
		poll.Done(time.Now(), time.Since(start), ok)
		if ok {
			fails, degraded = 0, false
		} else if fails++; fails >= 3 && !degraded {
			degraded = e.notify(core.ServeNotice{Topic: "engine", Reason: "the tracker could not be checked"})
		}
		if ctx.Err() != nil {
			return
		}
	}
}

// keepUnread is cur with the tasks old holds of the projects cur could not read.
func keepUnread(old, cur core.TaskSnapshot) core.TaskSnapshot {
	if len(cur.Unread) == 0 {
		return cur
	}
	cur.Issues = slices.Clone(cur.Issues) // the memo holds cur as it was read
	for _, is := range old.Issues {
		if slices.Contains(cur.Unread, taskview.ProjectOf(is.ID)) {
			cur.Issues = append(cur.Issues, is)
		}
	}
	return cur
}

// readAgain reports whether got holds a project of was, the ones a client could not read. It must be one this
// watcher reads (it failed here before, or got has its tasks): a client's read of all workspaces may name a project
// the watcher does not look at, and one that is merely absent has not come back.
func readAgain(was, failed []string, got core.TaskSnapshot) bool {
	return slices.ContainsFunc(was, func(p string) bool {
		return !slices.Contains(got.Unread, p) && (slices.Contains(failed, p) ||
			slices.ContainsFunc(got.Issues, func(is core.TaskIssue) bool { return taskview.ProjectOf(is.ID) == p }))
	})
}

// projectsFingerprinter is a tracker module that can tell, with no read, whether any project of the all-projects
// view changed; it answers core.ErrNoFingerprint when a tracker is selected or one can only be checked by reading.
type projectsFingerprinter interface {
	ProjectsFingerprint(context.Context) (string, error)
}

// maxWatchTasks bounds the tracker the tasks watcher keeps and compares by task (two copies are held at a
// diff): a bigger one is watched by its digest alone and every change is "full".
const maxWatchTasks = 5000

// maxUnreadSkip bounds the polls between two tries of a project that cannot be read (about ten minutes).
const maxUnreadSkip = 20

// changedIDs is every task a change touched, sorted: added, changed or removed, and those whose derived state moved
// with it (closing a blocker makes another task ready). Both sides are seen at the same moment, so the clock alone
// touches nothing. It is false when there are more than a notification can list, or an id twice.
func (e *Engine) changedIDs(old, cur core.TaskSnapshot) ([]string, bool) {
	at := e.cfg.Now()
	was, now := taskview.Build(old, at).State(), taskview.Build(cur, at).State()
	if was.Duplicates() || now.Duplicates() {
		return nil, false
	}
	ids := now.Moved(was)
	return ids, len(ids) <= maxNoticeIDs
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
func (e *Engine) guard(topic string, w *watch, run func()) {
	defer func() {
		if r := recover(); r != nil {
			e.drop(topic, w)
			e.tell(e.lifetime(), core.ServeNotice{Topic: "engine", Reason: "the " + topic + " watcher stopped after a provider failed; subscribe again"})
		}
	}()
	run()
}
