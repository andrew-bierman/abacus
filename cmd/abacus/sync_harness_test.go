//go:build unix

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// syncWait bounds every wait for a message or a process. It is only ever reached by a failure: the machine may be
// busy, and a watcher that found the tracker slow looks again only after up to a minute.
const syncWait = 2 * time.Minute

// syncWorld is one isolated machine: a home, a bd on PATH (the fake unless real) and the projects made in it.
type syncWorld struct {
	home, bin, root string
	env             []string
	real            bool
}

// newSyncWorld makes a world around the fake bd, or around the real one at realBd.
func newSyncWorld(t *testing.T, realBd string) *syncWorld {
	t.Helper()
	w := &syncWorld{home: t.TempDir(), bin: t.TempDir(), root: t.TempDir(), real: realBd != ""}
	target := realBd
	if !w.real {
		var err error
		if target, err = os.Executable(); err != nil {
			t.Fatal(err)
		}
	}
	// A link, not a script: a script just written can be "text file busy" while another test starts a process.
	if err := os.Symlink(target, filepath.Join(w.bin, "bd")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(w.bin, "fault"), 0o700); err != nil {
		t.Fatal(err)
	}
	w.env = []string{"HOME=" + w.home, "USER=abacus-test", "BEADS_ACTOR=abacus-test", "TMPDIR=" + t.TempDir(),
		"XDG_STATE_HOME=" + w.home + "/s", "XDG_CONFIG_HOME=" + w.home + "/c", "XDG_DATA_HOME=" + w.home + "/d", "XDG_CACHE_HOME=" + w.home + "/k",
		"BD_DISABLE_METRICS=1", "DO_NOT_TRACK=1",
		"ABACUS_LOGIN_PATH=0", // the login shell could put another bd in front
		"PATH=" + w.bin + ":/usr/bin:/bin", "ABACUS_TOOLS_DIR=" + w.home + "/tools"}
	t.Cleanup(func() { // before the folders go: end what a test left hanging
		_ = os.WriteFile(filepath.Join(w.bin, "stop"), nil, 0o600)
		w.waitNoBd(t)
	})
	return w
}

// project makes a tracker called name.
func (w *syncWorld) project(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(w.root, name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, errOut, code := w.exec(t, dir, "init", "--non-interactive", "--quiet", "--skip-agents", "--skip-hooks", "--prefix=tt"); code != 0 {
		t.Fatalf("bd init: exit %d: %s%s", code, out, errOut)
	}
	return dir
}

// exec runs bd in dir as another process of the user's would: abacus has no part in it.
func (w *syncWorld) exec(t *testing.T, dir string, args ...string) (out, errOut []byte, code int) {
	t.Helper()
	cmd := exec.Command(filepath.Join(w.bin, "bd"), args...)
	cmd.Dir, cmd.Env = dir, w.env
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	if err := cmd.Run(); cmd.ProcessState == nil {
		t.Fatalf("bd %v: %v", args, err)
	}
	return o.Bytes(), e.Bytes(), cmd.ProcessState.ExitCode()
}

// bd is exec for a change that must work. It returns the id in the answer, if there is one.
func (w *syncWorld) bd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, errOut, code := w.exec(t, dir, args...)
	if code != 0 {
		t.Fatalf("bd %v: exit %d: %s%s", args, code, out, errOut)
	}
	var one struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(out, &one)
	return one.ID
}

func (w *syncWorld) create(t *testing.T, dir, title string) string {
	t.Helper()
	id := w.bd(t, dir, "create", "--json", "--title="+title)
	if id == "" {
		t.Fatal("bd create gave no id")
	}
	return id
}

// fault makes the fake's verb (or VERB@PROJECT) misbehave until it is set to "".
func (w *syncWorld) fault(t *testing.T, verb, mode string) {
	t.Helper()
	p := filepath.Join(w.bin, "fault", verb)
	var err error
	if mode == "" {
		err = os.Remove(p)
	} else if err = os.WriteFile(p+".new", []byte(mode), 0o600); err == nil {
		err = os.Rename(p+".new", p)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// events are the lines of the fake's log that start with prefix.
func (w *syncWorld) events(prefix string) (lines []string) {
	raw, _ := os.ReadFile(filepath.Join(w.bin, "events"))
	for _, l := range strings.Split(string(raw), "\n") {
		if l != "" && strings.HasPrefix(l, prefix) {
			lines = append(lines, l)
		}
	}
	return lines
}

// waitEvent waits until the fake has logged more than n lines that start with prefix.
func (w *syncWorld) waitEvent(t *testing.T, prefix string, n int) {
	t.Helper()
	until(t, "bd to log "+strconv.Quote(prefix), func() bool { return len(w.events(prefix)) > n })
}

// waitNoBd waits until no fake bd runs: each holds a lock for as long as it lives, however it dies.
func (w *syncWorld) waitNoBd(t *testing.T) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(w.bin, "alive"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Error(err)
		return
	}
	defer f.Close()
	for end := time.Now().Add(20 * time.Second); syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Errorf("a bd that abacus started is still running; calls: %q", w.events(""))
			return
		}
	}
}

func until(t *testing.T, what string, done func() bool) {
	t.Helper()
	for end := time.Now().Add(syncWait); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("gave up waiting for %s", what)
		}
	}
}

// audit is the audit log every abacus of this world writes to.
func (w *syncWorld) audit(t *testing.T) (es []core.AuditEntry) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(w.home, "s", "abacus", "audit.jsonl"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if l == "" {
			continue
		}
		var e core.AuditEntry
		if err := json.Unmarshal([]byte(l), &e); err != nil {
			t.Fatalf("audit line %q: %v", l, err)
		}
		es = append(es, e)
	}
	return es
}

// syncClient is one `abacus serve --stdio` process and the client at the other end of its pipes.
type syncClient struct {
	w       *syncWorld
	cmd     *exec.Cmd
	in      io.WriteCloser
	log     *lockedLog
	notices chan core.ServeNotice // tasks.changed only
	exited  chan struct{}         // closed once the process has ended and all it wrote was read

	mu      sync.Mutex
	n       int
	waiting map[int]chan syncReply
	bad     string // the first line that is not the protocol
}

type syncReply struct {
	Result json.RawMessage `json:"result"`
	Error  *syncError      `json:"error"`
}

type syncError struct {
	Code    int                 `json:"code"`
	Message string              `json:"message"`
	Data    core.ServeErrorData `json:"data"`
}

type lockedLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// serve starts abacus on the tracker at dir, or on every project of the world when dir is "", and shakes hands.
func (w *syncWorld) serve(t *testing.T, dir string) *syncClient {
	t.Helper()
	args := []string{"serve", "--stdio"}
	env := append(slices.Clone(w.env), "ABACUS_TEST_AS_MAIN=1")
	if dir != "" {
		args = append(args, "--tracker", dir)
	} else {
		env = append(env, "ABACUS_ROOTS="+w.root)
	}
	c := &syncClient{w: w, cmd: exec.Command(os.Args[0], args...), log: &lockedLog{}, waiting: map[int]chan syncReply{},
		notices: make(chan core.ServeNotice, 64), exited: make(chan struct{})}
	c.cmd.Dir, c.cmd.Env, c.cmd.Stderr = w.home, env, c.log
	var err error
	if c.in, err = c.cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	out, err := c.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		c.readAll(out)
		_ = c.cmd.Wait()
		close(c.exited)
	}()
	t.Cleanup(func() {
		_ = c.cmd.Process.Kill()
		<-c.exited
		if t.Failed() {
			t.Logf("serve wrote to stderr: %s", c.log)
		}
	})
	var hello core.ServeInitialize
	c.ok(t, "initialize", map[string]any{"protocol_version": 1}, &hello)
	if hello.ProtocolVersion != 1 || !slices.Contains(hello.Capabilities.Methods, "tasks.since") || !slices.Contains(hello.Capabilities.Notifications, "tasks.changed") {
		t.Fatalf("initialize: %+v", hello)
	}
	return c
}

func (c *syncClient) readAll(out io.Reader) {
	rd := bufio.NewReaderSize(out, 1<<20)
	for {
		line, err := rd.ReadBytes('\n')
		if err != nil {
			return
		}
		var m struct {
			ID     int             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			syncReply
		}
		if err := json.Unmarshal(line, &m); err != nil {
			c.mu.Lock()
			if c.bad == "" {
				c.bad = string(line)
			}
			c.mu.Unlock()
			continue
		}
		switch {
		case m.Method == "tasks.changed":
			var n core.ServeNotice
			_ = json.Unmarshal(m.Params, &n)
			c.notices <- n
		case m.Method == "":
			c.mu.Lock()
			ch := c.waiting[m.ID]
			delete(c.waiting, m.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- m.syncReply
			}
		}
	}
}

// send starts a request; deadline 0 names none.
func (c *syncClient) send(t *testing.T, method string, params any, deadline time.Duration) (id int, reply chan syncReply) {
	t.Helper()
	reply = make(chan syncReply, 1)
	c.mu.Lock()
	c.n++
	id = c.n
	c.waiting[id] = reply
	c.mu.Unlock()
	m := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		m["params"] = params
	}
	if deadline > 0 {
		m["deadline_ms"] = deadline.Milliseconds()
	}
	c.write(t, m)
	return id, reply
}

func (c *syncClient) write(t *testing.T, m map[string]any) {
	t.Helper()
	line, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.in.Write(append(line, '\n')); err != nil {
		t.Fatalf("%s: %v (stderr: %s)", m["method"], err, c.log)
	}
}

func (c *syncClient) wait(t *testing.T, what string, reply chan syncReply) syncReply {
	t.Helper()
	var r syncReply
	select {
	case r = <-reply:
	case <-c.exited:
		select { // it may have answered and then ended
		case r = <-reply:
		default:
			t.Fatalf("%s: the server ended without an answer (stderr: %s)", what, c.log)
		}
	case <-time.After(syncWait):
		t.Fatalf("%s: no answer (stderr: %s)", what, c.log)
	}
	c.mu.Lock()
	bad := c.bad
	c.mu.Unlock()
	if bad != "" {
		t.Fatalf("stdout carries something that is not the protocol: %q", bad)
	}
	return r
}

// ok makes a request that must succeed.
func (c *syncClient) ok(t *testing.T, method string, params, out any) {
	t.Helper()
	_, reply := c.send(t, method, params, 0)
	r := c.wait(t, method, reply)
	if r.Error != nil {
		c.skipSlowRealBd(t, r.Error)
		t.Fatalf("%s: %+v", method, *r.Error)
	}
	if out != nil {
		if err := json.Unmarshal(r.Result, out); err != nil {
			t.Fatalf("%s: %v in %s", method, err, r.Result)
		}
	}
}

// refused makes a request that must fail.
func (c *syncClient) refused(t *testing.T, method string, params any, deadline time.Duration) *syncError {
	t.Helper()
	_, reply := c.send(t, method, params, deadline)
	r := c.wait(t, method, reply)
	if r.Error == nil {
		t.Fatalf("%s answered %s, want an error", method, r.Result)
	}
	return r.Error
}

// skipSlowRealBd ends a test of the real bd that ran into abacus's own time limit for a tool: that is the machine
// being too busy, not what the test is about. The fake never gets this excuse.
func (c *syncClient) skipSlowRealBd(t *testing.T, e *syncError) {
	t.Helper()
	if c.w.real && strings.Contains(e.Message, "timed out") {
		t.Skipf("the real bd took longer than abacus gives a tool: %s", e.Message)
	}
}

func (c *syncClient) since(t *testing.T, cursor string) core.TasksSince {
	t.Helper()
	var s core.TasksSince
	params := map[string]any{}
	if cursor != "" {
		params["fingerprint"] = cursor
	}
	c.ok(t, "tasks.since", params, &s)
	if s.Fingerprint == "" {
		t.Fatalf("tasks.since gave no cursor: %+v", s)
	}
	return s
}

// wantSince checks an answer: its kind, the ids of its rows, the ids removed and the total.
func wantSince(t *testing.T, s core.TasksSince, kind core.SinceKind, rows, removed []string, total int) {
	t.Helper()
	got := rowIDs(s)
	slices.Sort(rows)
	if s.Kind != kind || !slices.Equal(got, rows) || !slices.Equal(s.Removed, removed) || s.Total != total {
		t.Fatalf("tasks.since: %s rows %v removed %v total %d, want %s rows %v removed %v total %d", s.Kind, got, s.Removed, s.Total, kind, rows, removed, total)
	}
}

func rowIDs(s core.TasksSince) (ids []string) {
	for _, r := range s.Rows {
		ids = append(ids, r.ID)
	}
	return ids
}

func rowOf(t *testing.T, s core.TasksSince, id string) core.TaskRow {
	t.Helper()
	for _, r := range s.Rows {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("no row %s in %v", id, rowIDs(s))
	return core.TaskRow{}
}

func (c *syncClient) subscribe(t *testing.T) {
	t.Helper()
	var s core.ServeSubscribed
	c.ok(t, "subscribe", map[string]any{"topics": []string{"tasks"}}, &s)
	if !slices.Equal(s.Active, []string{"tasks"}) {
		t.Fatalf("subscribe: %+v", s)
	}
}

func (c *syncClient) changed(t *testing.T) core.ServeNotice {
	t.Helper()
	select {
	case n := <-c.notices:
		return n
	case <-c.exited:
		t.Fatalf("the server ended (stderr: %s)", c.log)
	case <-time.After(syncWait):
		t.Fatal("no tasks.changed")
	}
	return core.ServeNotice{}
}

func (c *syncClient) plan(t *testing.T, verb string, params map[string]any) core.ServePlan {
	t.Helper()
	var p core.ServePlan
	c.ok(t, "plan.task."+verb, params, &p)
	if p.PlanID == "" {
		t.Fatalf("plan.task.%s gave no plan: %+v", verb, p)
	}
	return p
}

// do plans a change and applies it, and returns the id of the task.
func (c *syncClient) do(t *testing.T, verb string, params map[string]any) string {
	t.Helper()
	var a core.ServeApplied
	c.ok(t, "apply", map[string]any{"plan_id": c.plan(t, verb, params).PlanID}, &a)
	if a.Outcome != "applied" || a.Task == nil || a.Task.ID == "" {
		t.Fatalf("apply %s: %+v", verb, a)
	}
	return a.Task.ID
}

// ended waits for the process to exit cleanly with no bd left behind.
func (c *syncClient) ended(t *testing.T) {
	t.Helper()
	select {
	case <-c.exited:
	case <-time.After(syncWait):
		t.Fatal("the server did not exit")
	}
	if code := c.cmd.ProcessState.ExitCode(); code != 0 {
		t.Fatalf("exit %d (stderr: %s)", code, c.log)
	}
	c.w.waitNoBd(t)
}

func (c *syncClient) shutdown(t *testing.T) {
	t.Helper()
	c.ok(t, "shutdown", nil, nil)
	c.ended(t)
}
