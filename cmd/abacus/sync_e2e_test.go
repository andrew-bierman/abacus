//go:build unix

package main

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// End-to-end tests of the tracker sync (docs/serve-protocol.md): the real abacus process over its pipes, with bd as
// a real child process. They use the fake bd of sync_fakebd_test.go, which can fail on request; the two tests that
// hold the fake to the real bd skip where that is not installed.

// realBd is the bd on PATH. It skips without one, and when the temp folder is below a tracker: bd looks upwards and
// would use that one.
func realBd(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("bd")
	if err != nil {
		t.Skip("bd is not installed")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if above := trackerAbove(dir); above != "" {
		t.Skipf("the temp folder is below a tracker (%s): set TMPDIR elsewhere", above)
	}
	return p
}

// The same commands to the fake and to the real bd: the same exit code, JSON and error text, ids and times apart.
func TestSyncFakeBdAnswersLikeRealBd(t *testing.T) {
	t.Parallel()
	bd := realBd(t)
	if out, _ := exec.Command(bd, "--version").Output(); !strings.Contains(string(out), " 1.3.4 ") {
		t.Skipf("the fake is bd 1.3.4, this is %s", out)
	}
	fake, real := newSyncWorld(t, ""), newSyncWorld(t, bd)
	fdir, rdir := fake.project(t, "p"), real.project(t, "p")
	fids, rids := map[string]string{}, map[string]string{}
	for _, step := range []struct {
		makes string // the name later steps give the created task
		args  string
	}{
		{"", "--readonly version --json"},
		{"A", "create --json --title=one --priority=1"},
		{"B", "create --json --title=two"},
		{"", "dep add B A --json"},
		{"", "--readonly show A --json"},
		{"", "--readonly show B --json"},
		{"", "update A --json --title=uno --status=in_progress --if-status=open"},
		{"", "update A --json --status=open --if-status=open"},
		{"", "close B --json"}, // A blocks it
		{"", "close A --json"},
		{"", "--readonly show tt-none --json"},
		{"", "--readonly export"},
		{"", "delete A --force --json"},
		{"", "--readonly export"},
	} {
		run := func(w *syncWorld, dir string, ids map[string]string) string {
			args := []string{"-C", dir}
			for _, a := range strings.Fields(step.args) {
				if id := ids[a]; id != "" {
					a = id
				}
				args = append(args, a)
			}
			out, errOut, code := w.exec(t, dir, args...)
			if step.makes != "" {
				var one struct {
					ID string `json:"id"`
				}
				if json.Unmarshal(out, &one) != nil || one.ID == "" {
					t.Fatalf("bd %s: %s%s", step.args, out, errOut)
				}
				ids[step.makes] = one.ID
			}
			return fmt.Sprintf("exit %d\n%s\nstderr: %s", code, plainBd(string(out), ids), plainBd(string(errOut), ids))
		}
		if f, r := run(fake, fdir, fids), run(real, rdir, rids); f != r {
			t.Errorf("bd %s\n--- fake ---\n%s\n--- real ---\n%s", step.args, f, r)
		}
	}
}

var bdTimeRE = regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?Z`)

// plainBd is bd's output with what differs between two runs taken out: ids become names, times one word, and JSON
// (a document, or a line each, in any order) gets sorted keys without the revision and the build.
func plainBd(s string, ids map[string]string) string {
	for name, id := range ids {
		s = strings.ReplaceAll(s, id, name)
	}
	s = strings.TrimSpace(bdTimeRE.ReplaceAllString(s, "TIME"))
	plain := func(doc string) (string, bool) {
		var v any
		if json.Unmarshal([]byte(doc), &v) != nil {
			return doc, false
		}
		list, ok := v.([]any)
		if !ok {
			list = []any{v}
		}
		for _, x := range list {
			if m, ok := x.(map[string]any); ok {
				for _, k := range []string{"revision", "build", "branch", "commit"} {
					delete(m, k)
				}
			}
		}
		b, _ := json.Marshal(v)
		return string(b), true
	}
	if one, ok := plain(s); ok {
		return one
	}
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i], _ = plain(lines[i])
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// The whole round: a full read, nothing new, a change made elsewhere, then a create, an update and a close through one
// server, each seen by a second one on the same tracker.
func TestSyncRound(t *testing.T) {
	t.Parallel()
	t.Run("fake bd", func(t *testing.T) { t.Parallel(); syncRound(t, "") })
	t.Run("real bd", func(t *testing.T) { t.Parallel(); syncRound(t, realBd(t)) })
}

func syncRound(t *testing.T, bd string) {
	w := newSyncWorld(t, bd)
	p := w.project(t, "p")
	one := w.create(t, p, "one")
	a, b := w.serve(t, p), w.serve(t, p) // b reads less often: with the real bd each read and write takes seconds

	sa := a.since(t, "")
	wantSince(t, sa, core.SinceFull, []string{one}, nil, 1)
	again := a.since(t, sa.Fingerprint)
	wantSince(t, again, core.SinceDelta, nil, nil, 1)
	if again.Fingerprint != sa.Fingerprint {
		t.Errorf("the cursor moved from %s to %s though nothing did", sa.Fingerprint, again.Fingerprint)
	}

	w.bd(t, p, "update", one, "--json", "--title=uno")
	sa = a.since(t, sa.Fingerprint)
	wantSince(t, sa, core.SinceDelta, []string{one}, nil, 1)
	if got := rowOf(t, sa, one).Title; got != "uno" {
		t.Errorf("title %q", got)
	}

	sb := b.since(t, "")
	two := a.do(t, "create", map[string]any{"title": "two", "priority": 1})
	sb = b.since(t, sb.Fingerprint)
	wantSince(t, sb, core.SinceDelta, []string{two}, nil, 2)
	if r := rowOf(t, sb, two); r.Title != "two" || r.Priority != 1 || r.Status != "open" {
		t.Errorf("created: %+v", r)
	}
	a.do(t, "update", map[string]any{"id": two, "title": "dos", "status": "in_progress"})
	sb = b.since(t, sb.Fingerprint)
	wantSince(t, sb, core.SinceDelta, []string{two}, nil, 2)
	if r := rowOf(t, sb, two); r.Title != "dos" || r.Status != "in_progress" {
		t.Errorf("updated: %+v", r)
	}
	a.do(t, "close", map[string]any{"id": two, "reason": "done"})
	sb = b.since(t, sb.Fingerprint)
	wantSince(t, sb, core.SinceDelta, []string{two}, nil, 2)
	if r := rowOf(t, sb, two); r.Status != "closed" {
		t.Errorf("closed: %+v", r)
	}
	// the server that wrote sees its own three writes, and a task deleted elsewhere, as one change
	w.bd(t, p, "delete", one, "--force", "--json")
	wantSince(t, a.since(t, sa.Fingerprint), core.SinceDelta, []string{two}, []string{one}, 1)
	a.shutdown(t)
	b.shutdown(t)
}

// A change made by another process is announced, and the ids in the notice are the ones the next tasks.since gives:
// edited, freed by a closed blocker, and deleted.
func TestSyncExternalChangeIsAnnouncedWithItsIDs(t *testing.T) {
	t.Parallel()
	w := newSyncWorld(t, "")
	p := w.project(t, "p")
	blocker, held := w.create(t, p, "blocker"), w.create(t, p, "held")
	w.create(t, p, "bystander")
	w.bd(t, p, "dep", "add", held, blocker, "--json")
	c := w.serve(t, p)
	s := c.since(t, "")
	if r := rowOf(t, s, held); !r.Blocked || r.Ready {
		t.Fatalf("held: %+v", r)
	}
	c.subscribe(t)
	var seq uint64
	for i, step := range []struct {
		args          []string
		rows, removed []string
		total         int
	}{
		{[]string{"update", blocker, "--json", "--title=renamed"}, []string{blocker}, nil, 3},
		{[]string{"close", blocker, "--json"}, []string{blocker, held}, nil, 3}, // held was not edited: it became ready
		{[]string{"delete", held, "--force", "--json"}, []string{blocker}, []string{held}, 2},
	} {
		w.bd(t, p, step.args...)
		n := c.changed(t)
		if n.Topic != "tasks" || n.Reason != "fingerprint" || n.Fingerprint == "" || n.Seq <= seq {
			t.Errorf("%v: notice %+v after seq %d", step.args, n, seq)
		}
		seq = n.Seq
		s = c.since(t, s.Fingerprint)
		wantSince(t, s, core.SinceDelta, step.rows, step.removed, step.total)
		want := slices.Sorted(slices.Values(append(rowIDs(s), s.Removed...)))
		// The first notice may come before the watcher has its baseline, and is then "full", as documented.
		if first := i == 0 && n.Kind == "full" && len(n.ChangedIDs) == 0; !first && (n.Kind != "ids" || !slices.Equal(n.ChangedIDs, want)) {
			t.Errorf("%v: the notice says %s %v, tasks.since %v", step.args, n.Kind, n.ChangedIDs, want)
		}
	}
}

// A task that moved between plan and apply is not written, and nothing reaches bd or the audit log.
func TestSyncStalePlanIsRefused(t *testing.T) {
	t.Parallel()
	w := newSyncWorld(t, "")
	p := w.project(t, "p")
	c := w.serve(t, p)
	for verb, params := range map[string]map[string]any{
		"close":  {},
		"update": {"status": "in_progress"},
	} {
		id := w.create(t, p, "one")
		params["id"] = id
		plan := c.plan(t, verb, params)
		w.bd(t, p, "update", id, "--json", "--status=deferred") // someone else
		calls := len(w.events("call p " + verb))
		for range 2 { // the plan is spent: again gives the same answer
			e := c.refused(t, "apply", map[string]any{"plan_id": plan.PlanID}, 0)
			if e.Data.Code != core.CodeChanged || e.Data.Outcome != "changed" || !e.Data.Retryable {
				t.Errorf("%s: %+v", verb, *e)
			}
		}
		if got := w.events("call p " + verb); len(got) != calls {
			t.Errorf("%s: bd was asked to write: %q", verb, got[calls:])
		}
		if r := rowOf(t, c.since(t, ""), id); r.Status != "deferred" {
			t.Errorf("%s: the task is now %s", verb, r.Status)
		}
	}
	if es := w.audit(t); len(es) != 0 {
		t.Errorf("audited: %+v", es)
	}

	// A move after abacus's own check, at the last moment, is caught by bd's guard.
	id := w.create(t, p, "late")
	plan := c.plan(t, "update", map[string]any{"id": id, "status": "in_progress"})
	w.fault(t, "update", faultRace)
	e := c.refused(t, "apply", map[string]any{"plan_id": plan.PlanID}, 0)
	w.fault(t, "update", "")
	if e.Data.Code != core.CodeChanged || e.Data.Outcome != "changed" {
		t.Errorf("late: %+v", *e)
	}
	if r := rowOf(t, c.since(t, ""), id); r.Status != "blocked" {
		t.Errorf("late: the task is now %s, want the other writer's blocked", r.Status)
	}
}

// A plan is used once: by one of two applies at the same moment, never again, and never by another server.
func TestSyncReplayedApplyWritesOnce(t *testing.T) {
	t.Parallel()
	w := newSyncWorld(t, "")
	p := w.project(t, "p")
	c, other := w.serve(t, p), w.serve(t, p)
	plan := c.plan(t, "create", map[string]any{"title": "once"})
	apply := map[string]any{"plan_id": plan.PlanID}

	wrong := map[string]any{"plan_id": plan.PlanID, "expected_digest": strings.Repeat("0", 64)}
	if e := c.refused(t, "apply", wrong, 0); e.Data.Code != core.CodeChanged { // and the plan stays held
		t.Errorf("another digest: %+v", *e)
	}
	if e := other.refused(t, "apply", apply, 0); e.Data.Code != core.CodeNotFound {
		t.Errorf("another server: %+v", *e)
	}
	_, r1 := c.send(t, "apply", apply, 0)
	_, r2 := c.send(t, "apply", apply, 0)
	won := 0
	for _, r := range []syncReply{c.wait(t, "apply", r1), c.wait(t, "apply", r2)} {
		if r.Error == nil {
			won++
		} else if r.Error.Data.Code != core.CodeAlreadyApplied {
			t.Errorf("the second apply: %+v", *r.Error)
		}
	}
	if won != 1 {
		t.Errorf("%d of two applies wrote", won)
	}
	if e := c.refused(t, "apply", apply, 0); e.Data.Code != core.CodeAlreadyApplied {
		t.Errorf("a later apply: %+v", *e)
	}
	if calls := w.events("call p create"); len(calls) != 1 {
		t.Errorf("bd was asked %d times: %q", len(calls), calls)
	}
	if s := other.since(t, ""); s.Total != 1 {
		t.Errorf("%d tasks", s.Total)
	}
}

// bd failing, dying, hanging past the deadline or printing a cut-off document is an error of that read. The next good
// read from the same cursor gives what changed, and never a task as removed.
func TestSyncFailedReadLosesNothing(t *testing.T) {
	t.Parallel()
	w := newSyncWorld(t, "")
	p := w.project(t, "p")
	id := w.create(t, p, "one")
	w.create(t, p, "two")
	c := w.serve(t, p)
	s := c.since(t, "")
	for _, f := range []struct {
		mode     string
		deadline time.Duration
		code     core.ErrorCode
	}{
		{faultFail, 0, core.CodeFailed},
		{faultKill, 0, core.CodeFailed},
		{faultMalformed, 0, core.CodeFailed},
		{faultHang, 2 * time.Second, core.CodeTimeout},
	} {
		w.bd(t, p, "update", id, "--json", "--title=after "+f.mode) // else the cursor is current and nothing is read
		w.fault(t, "export", f.mode)
		for _, method := range []string{"tasks.since", "tasks.list"} {
			params := map[string]any{}
			if method == "tasks.since" {
				params["fingerprint"] = s.Fingerprint
			}
			if e := c.refused(t, method, params, f.deadline); e.Data.Code != f.code || e.Data.Retryable != (f.code == core.CodeTimeout) {
				t.Errorf("%s, %s: %+v", f.mode, method, *e)
			}
		}
		w.fault(t, "export", "")
		s = c.since(t, s.Fingerprint)
		wantSince(t, s, core.SinceDelta, []string{id}, nil, 2)
		if got := rowOf(t, s, id).Title; got != "after "+f.mode {
			t.Errorf("%s: title %q", f.mode, got)
		}
	}
	c.shutdown(t) // and the bd that hung is gone
}

// A watcher that cannot read the tracker still says it changed, without naming tasks; the refetch after bd recovers
// has them all.
func TestSyncChangeIsAnnouncedWhileReadsFail(t *testing.T) {
	t.Parallel()
	w := newSyncWorld(t, "")
	p := w.project(t, "p")
	one, two := w.create(t, p, "one"), w.create(t, p, "two")
	c := w.serve(t, p)
	s := c.since(t, "")
	c.subscribe(t)
	w.fault(t, "export", faultMalformed)
	w.bd(t, p, "update", one, "--json", "--title=uno")
	if n := c.changed(t); n.Kind != "full" || len(n.ChangedIDs) != 0 {
		t.Errorf("notice %+v, want full", n)
	}
	w.bd(t, p, "update", two, "--json", "--title=dos")
	w.fault(t, "export", "")
	wantSince(t, c.since(t, s.Fingerprint), core.SinceDelta, []string{one, two}, nil, 2)
}

// A write whose bd was cut off, or whose answer was lost, may have happened: the outcome is unknown, never "not
// applied", and the next read says which.
func TestSyncInterruptedWriteIsUnknown(t *testing.T) {
	t.Parallel()
	w := newSyncWorld(t, "")
	p := w.project(t, "p")
	c := w.serve(t, p)
	s := c.since(t, "")
	total := 0
	for _, f := range []struct {
		name, mode string
		cancel     bool // the client gives up; else abacus's own limit or bd's death ends it
		unknown    bool
		landed     bool
	}{
		{"killed after the write", faultCommitKill, false, true, true},
		{"killed before the write", faultKill, false, true, false},
		{"a cut-off answer", faultMalformed, false, true, true},
		{"cancelled", faultCommitHang, true, true, true},
		{"timed out", faultCommitHang, false, true, true},
		{"refused by bd", faultFail, false, false, false}, // the contrast: bd said no
	} {
		id := w.create(t, p, f.name)
		total++
		plan := c.plan(t, "close", map[string]any{"id": id})
		w.fault(t, "close", f.mode)
		committed := len(w.events("committed close"))
		req, reply := c.send(t, "apply", map[string]any{"plan_id": plan.PlanID}, 0)
		if f.cancel {
			w.waitEvent(t, "committed close", committed)
			c.write(t, map[string]any{"jsonrpc": "2.0", "method": "$/cancelRequest", "params": map[string]any{"id": req}})
		}
		r := c.wait(t, f.name, reply)
		w.fault(t, "close", "")
		code, outcome, phase := core.CodeUnknownOutcome, "unknown", "unknown"
		if !f.unknown {
			code, outcome, phase = core.CodeFailed, "not_applied", "error"
		}
		if r.Error == nil {
			t.Fatalf("%s: applied: %s", f.name, r.Result)
		}
		if d := r.Error.Data; d.Code != code || d.Outcome != outcome || d.UnknownOutcome != f.unknown || d.Retryable || d.PlanID != plan.PlanID || d.PlanDigest != plan.PlanDigest {
			t.Errorf("%s: %+v", f.name, *r.Error)
		}
		if es := w.audit(t); len(es) != 2*total || es[len(es)-2].Phase != "attempt" || es[len(es)-1].Phase != phase {
			t.Errorf("%s: audit %+v", f.name, es)
		}
		if e := c.refused(t, "apply", map[string]any{"plan_id": plan.PlanID}, 0); e.Data.Code != core.CodeAlreadyApplied {
			t.Errorf("%s: applied again: %+v", f.name, *e)
		}
		s = c.since(t, s.Fingerprint)
		wantSince(t, s, core.SinceDelta, []string{id}, nil, total)
		if got := rowOf(t, s, id).Status == "closed"; got != f.landed {
			t.Errorf("%s: closed is %v, want %v", f.name, got, f.landed)
		}
	}
	c.shutdown(t)
}

// A cursor of a server that is gone is not known to the next one: it gets everything, once.
func TestSyncOldCursorAfterRestartIsFull(t *testing.T) {
	t.Parallel()
	w := newSyncWorld(t, "")
	p := w.project(t, "p")
	kept, gone := w.create(t, p, "kept"), w.create(t, p, "gone")
	c := w.serve(t, p)
	old := c.since(t, "").Fingerprint
	c.shutdown(t)
	w.bd(t, p, "delete", gone, "--force", "--json")
	added := w.create(t, p, "added")

	c = w.serve(t, p)
	s := c.since(t, old)
	wantSince(t, s, core.SinceFull, []string{kept, added}, nil, 2)
	wantSince(t, c.since(t, s.Fingerprint), core.SinceDelta, nil, nil, 2)
}

// With every project shown together, one that cannot be read has not lost its tasks, and holds up no other.
func TestSyncUnreadableProjectKeepsItsTasks(t *testing.T) {
	t.Parallel()
	w := newSyncWorld(t, "")
	ids := map[string]string{} // by project: the same bare id in each
	all := []string{}
	for _, name := range []string{"alpha", "beta", "gamma"} {
		ids[name] = w.create(t, w.project(t, name), name)
		all = append(all, name+":"+ids[name])
	}
	edit := func(name, title string) {
		t.Helper()
		w.bd(t, w.root+"/"+name, "update", ids[name], "--json", "--title="+title)
	}
	c := w.serve(t, "")
	s := c.since(t, "")
	wantSince(t, s, core.SinceFull, all, nil, 3)

	edit("alpha", "a2")
	edit("beta", "b2") // else beta is not read again
	w.fault(t, "export@beta", faultFail)
	s = c.since(t, s.Fingerprint)
	wantSince(t, s, core.SinceDelta, []string{"alpha:" + ids["alpha"]}, nil, 3)
	var list core.TaskListReport
	c.ok(t, "tasks.list", map[string]any{}, &list)
	if len(list.Rows) != 2 || !strings.Contains(strings.Join(list.Warnings, "\n"), "beta") {
		t.Errorf("the list has %d rows and warns %q, want alpha, gamma and a word about beta", len(list.Rows), list.Warnings)
	}

	w.fault(t, "export@beta", faultHang)
	edit("beta", "b3")
	if e := c.refused(t, "tasks.since", map[string]any{"fingerprint": s.Fingerprint}, 2*time.Second); e.Data.Code != core.CodeTimeout {
		t.Errorf("one project hangs: %+v", *e)
	}

	w.fault(t, "export@beta", "")
	edit("beta", "b4")
	s = c.since(t, s.Fingerprint)
	wantSince(t, s, core.SinceDelta, []string{"beta:" + ids["beta"]}, nil, 3)
	if got := rowOf(t, s, "beta:"+ids["beta"]).Title; got != "b4" {
		t.Errorf("title %q", got)
	}
	c.shutdown(t)
}

// After unsubscribe nothing more is announced. A second, subscribed server on the same tracker is the clock: once it
// has announced two more changes, a watcher left running in the first would have looked too.
func TestSyncUnsubscribeStopsTheNotices(t *testing.T) {
	t.Parallel()
	w := newSyncWorld(t, "")
	p := w.project(t, "p")
	id := w.create(t, p, "one")
	quiet, clock := w.serve(t, p), w.serve(t, p)
	quiet.subscribe(t)
	clock.subscribe(t)
	w.bd(t, p, "update", id, "--json", "--title=first")
	quiet.changed(t) // it was watching
	clock.changed(t)
	var u core.ServeSubscribed
	quiet.ok(t, "unsubscribe", map[string]any{"topics": []string{"tasks"}}, &u)
	if len(u.Active) != 0 {
		t.Errorf("still active: %v", u.Active)
	}
	for _, title := range []string{"second", "third"} {
		w.bd(t, p, "update", id, "--json", "--title="+title)
		clock.changed(t)
	}
	if s := quiet.since(t, ""); rowOf(t, s, id).Title != "third" { // the answer comes after any notice already sent
		t.Errorf("%+v", s.Rows)
	}
	select {
	case n := <-quiet.notices:
		t.Errorf("announced after unsubscribe: %+v", n)
	default:
	}
	quiet.shutdown(t)
	clock.shutdown(t)
}

// However the server is ended, with a bd that hangs under it, it answers what was asked, exits 0 and leaves no child.
func TestSyncShutdownLeavesNoChild(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*testing.T, *syncClient){
		"shutdown":     func(t *testing.T, c *syncClient) { c.ok(t, "shutdown", nil, nil) },
		"end of input": func(_ *testing.T, c *syncClient) { _ = c.in.Close() },
		"SIGTERM":      func(_ *testing.T, c *syncClient) { _ = c.cmd.Process.Signal(syscall.SIGTERM) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newSyncWorld(t, "")
			p := w.project(t, "p")
			w.create(t, p, "one")
			c := w.serve(t, p)
			w.fault(t, "export", faultHang)
			c.subscribe(t) // its watcher reads too
			_, reply := c.send(t, "tasks.since", map[string]any{}, 0)
			w.waitEvent(t, "fault hang export", 0)
			end(t, c)
			if r := c.wait(t, "tasks.since", reply); r.Error == nil || r.Error.Data.Code != core.CodeTimeout {
				t.Errorf("the read in flight: %+v", r)
			}
			c.ended(t)
		})
	}
	t.Run("during a write", func(t *testing.T) {
		t.Parallel()
		w := newSyncWorld(t, "")
		p := w.project(t, "p")
		c := w.serve(t, p)
		plan := c.plan(t, "create", map[string]any{"title": "one"})
		w.fault(t, "create", faultCommitHang)
		_, reply := c.send(t, "apply", map[string]any{"plan_id": plan.PlanID}, 0)
		w.waitEvent(t, "committed create", 0)
		c.ok(t, "shutdown", nil, nil) // answered last
		select {
		case r := <-reply:
			if r.Error == nil || r.Error.Data.Code != core.CodeUnknownOutcome || r.Error.Data.Outcome != "unknown" {
				t.Errorf("the write in flight: %+v", r)
			}
		default:
			t.Error("shutdown was answered before the write in flight")
		}
		c.ended(t)
	})
}
