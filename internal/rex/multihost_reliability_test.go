package rex

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestMultiHostErrorsAttributeHostAndSanitizedStderr(t *testing.T) {
	f := fleetFake(t)
	f.resp["-S macmini "+lsLocal] = resp{
		exit:   1,
		stderr: "\n\x1b[31mconnection refused\x1b[0m\nsecond line ignored",
	}
	f.resp["-S hetzner "+lsLocal] = resp{
		exit: -1,
		err:  core.ErrTimedOut,
	}
	f.resp["-S drift "+lsLocal] = resp{
		out: `{"not_sessions":[]}`,
	}
	m := readyMod(t, f, nil)
	m.o.Hosts = []string{"macmini", "hetzner", "drift"}

	rep, err := m.Workspace(context.Background(), []core.WorkspaceItem{
		{ID: "LAM-1"},
		{ID: "LAM-2", Host: "macmini"},
		{ID: "LAM-3", Host: "hetzner"},
		{ID: "LAM-4", Host: "drift"},
	})
	if err != nil {
		t.Fatalf("Workspace error = %v", err)
	}
	if rep.State != core.Degraded {
		t.Fatalf("State = %v, want Degraded (%+v)", rep.State, rep)
	}
	for _, want := range []string{
		"macmini: reading sessions exited 1 (connection refused)",
		"hetzner: reading sessions timed out",
		"drift: unrecognized rex ls output",
	} {
		if !strings.Contains(rep.Reason, want) {
			t.Errorf("Reason = %q, missing %q", rep.Reason, want)
		}
	}
	if strings.Contains(rep.Reason, "\x1b") || strings.Contains(rep.Reason, "second line") {
		t.Errorf("Reason leaked escape or extra stderr line: %q", rep.Reason)
	}

	// Unrecognized schema on a remote host still wraps errUnrecognized.
	res, _ := m.read(context.Background(), "drift")
	if !errors.Is(res.err, errUnrecognized) {
		t.Fatalf("drift err = %v, want errors.Is(errUnrecognized)", res.err)
	}

	// Local host failures have no leading host prefix.
	fLocal := fleetFake(t)
	mLocal := readyMod(t, fLocal, nil)
	fLocal.mu.Lock()
	fLocal.resp[lsLocal] = resp{exit: 1, stderr: "socket denied"}
	fLocal.mu.Unlock()
	localRes := mLocal.sessions(context.Background(), "")
	if localRes.err == nil || localRes.err.Error() != "reading sessions exited 1 (socket denied)" {
		t.Fatalf("local err = %v", localRes.err)
	}
}

func TestCaptureAttributesRemoteHostAndStderr(t *testing.T) {
	p := core.Placement{Host: "macmini", Session: "session:01234567", Block: "block:01234567"}

	f := fleetFake(t)
	f.resp[strings.Join(captureArgv("macmini", p.Session, p.Block), " ")] = resp{
		exit:   1,
		stderr: "\x1b[1mpane not found\x1b[0m\ntraceback",
	}
	m := readyMod(t, f, nil)
	m.o.Hosts = []string{"macmini"}

	_, err := m.Capture(context.Background(), p)
	if err == nil || err.Error() != "macmini: the terminal could not be read (exit 1: pane not found)" {
		t.Fatalf("Capture exit 1 err = %v", err)
	}

	f.mu.Lock()
	f.resp[strings.Join(captureArgv("macmini", p.Session, p.Block), " ")] = resp{
		exit: -1,
		err:  core.ErrTimedOut,
	}
	f.mu.Unlock()
	_, err = m.Capture(context.Background(), p)
	if err == nil || err.Error() != "macmini: reading the terminal timed out" {
		t.Fatalf("Capture timeout err = %v", err)
	}

	f.mu.Lock()
	f.resp[strings.Join(captureArgv("macmini", p.Session, p.Block), " ")] = resp{exit: exitNoServer}
	f.mu.Unlock()
	_, err = m.Capture(context.Background(), p)
	if !errors.Is(err, errNoServer) {
		t.Fatalf("Capture exitNoServer err = %v, want errNoServer", err)
	}
}

type blockingRunner struct {
	mu      sync.Mutex
	calls   atomic.Int32
	started chan struct{}
	release chan struct{}
	onCall  func(ctx context.Context, n int32, args []string) ([]byte, int, error)
}

func (b *blockingRunner) Run(ctx context.Context, _ string, args ...string) ([]byte, int, error) {
	n := b.calls.Add(1)
	if b.onCall != nil {
		return b.onCall(ctx, n, args)
	}
	select {
	case b.started <- struct{}{}:
	default:
	}
	select {
	case <-b.release:
		return []byte(`{"sessions":[{"session_id":"session:s1","label":"LAM-1"}]}`), 0, nil
	case <-ctx.Done():
		return nil, -1, fmt.Errorf("%w: %w", core.ErrCanceled, ctx.Err())
	}
}

func TestConcurrentReadsCoalescePerHost(t *testing.T) {
	r := &blockingRunner{
		started: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	m := New(Options{Runner: r, Hosts: []string{"macmini"}, CacheTTL: 5 * time.Second})

	const callers = 8
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, _ := m.read(context.Background(), "macmini")
			if res.err != nil {
				errs <- res.err
				return
			}
			if len(res.ss) != 1 || res.ss[0].ID != "session:s1" {
				errs <- fmt.Errorf("unexpected sessions: %+v", res.ss)
			}
		}()
	}
	<-r.started
	time.Sleep(15 * time.Millisecond)
	close(r.release)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if got := r.calls.Load(); got != 1 {
		t.Fatalf("subprocesses spawned = %d, want 1", got)
	}
}

func TestConcurrentReadRetriesWhenLeaderCanceled(t *testing.T) {
	firstStarted := make(chan struct{}, 1)
	r := &blockingRunner{
		onCall: func(ctx context.Context, n int32, _ []string) ([]byte, int, error) {
			if n == 1 {
				select {
				case firstStarted <- struct{}{}:
				default:
				}
				<-ctx.Done()
				return nil, -1, fmt.Errorf("%w: %w", core.ErrCanceled, ctx.Err())
			}
			return []byte(`{"sessions":[{"session_id":"session:s2","label":"LAM-2"}]}`), 0, nil
		},
	}
	m := New(Options{Runner: r, Hosts: []string{"macmini"}, CacheTTL: 5 * time.Second})

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	leaderDone := make(chan lsResult, 1)
	go func() {
		res, _ := m.read(leaderCtx, "macmini")
		leaderDone <- res
	}()
	<-firstStarted

	waiterDone := make(chan lsResult, 1)
	go func() {
		res, _ := m.read(context.Background(), "macmini")
		waiterDone <- res
	}()
	time.Sleep(15 * time.Millisecond)
	cancelLeader()

	if lr := <-leaderDone; lr.err == nil {
		t.Fatal("canceled leader unexpectedly succeeded")
	}
	wr := <-waiterDone
	if wr.err != nil || len(wr.ss) != 1 || wr.ss[0].ID != "session:s2" {
		t.Fatalf("live waiter = %+v, want retry success with session:s2", wr)
	}
	if got := r.calls.Load(); got != 2 {
		t.Fatalf("calls = %d, want 2 (1 canceled leader + 1 waiter retry)", got)
	}
}

func TestConcurrentRefreshHostsCoalesces(t *testing.T) {
	hostsJSON := fixture(t, "hosts-list.json")
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	r := &blockingRunner{
		onCall: func(ctx context.Context, _ int32, _ []string) ([]byte, int, error) {
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-release:
				return []byte(hostsJSON), 0, nil
			case <-ctx.Done():
				return nil, -1, ctx.Err()
			}
		},
	}
	m := New(Options{
		Runner:       r,
		HostsFromRex: true,
		LookPath:     func(string) (string, error) { return "/fake/rex", nil },
	})
	m.Find("rex", "", m.o.LookPath)

	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.refreshHosts(context.Background())
		}()
	}
	<-started
	time.Sleep(15 * time.Millisecond)
	close(release)
	wg.Wait()

	if got := r.calls.Load(); got != 1 {
		t.Fatalf("hosts list calls = %d, want 1", got)
	}
	if got := m.allowedHosts(); len(got) == 0 || got[0] != "work-box" {
		t.Fatalf("allowedHosts = %v, want work-box first", got)
	}
}

func TestReadBlocksStopsSchedulingAfterContextDone(t *testing.T) {
	var calls atomic.Int32
	r := &blockingRunner{
		onCall: func(ctx context.Context, _ int32, _ []string) ([]byte, int, error) {
			calls.Add(1)
			<-ctx.Done()
			return nil, -1, ctx.Err()
		},
	}
	m := New(Options{Runner: r})
	var ss []session
	for i := range maxBlockSessions {
		ss = append(ss, session{ID: fmt.Sprintf("session:%08d", i)})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	by, win := m.readBlocks(ctx, "macmini", ss)
	if len(by) != 0 || len(win) != 0 {
		t.Fatalf("expected empty maps on timeout, got %v / %v", by, win)
	}
	// At least one call must start, and at most readParallel sessions (each doing 2 calls:
	// block ls + window ls) should have started before ctx expired, far fewer than maxBlockSessions*2.
	if got := calls.Load(); got < 1 || got > readParallel*2 {
		t.Fatalf("scheduled %d calls after timeout, want in [1, %d]", got, readParallel*2)
	}
}
