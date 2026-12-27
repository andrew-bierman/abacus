package lambe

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

// blockingCallRunner blocks the first command until release is closed, recording every argv.
type blockingCallRunner struct {
	started chan struct{}
	release chan struct{}
	out     string
	exit    int
	err     error
	calls   atomic.Int32
	mu      sync.Mutex
	argvs   []string
}

func (b *blockingCallRunner) Run(ctx context.Context, _ string, args ...string) ([]byte, int, error) {
	n := b.calls.Add(1)
	b.mu.Lock()
	b.argvs = append(b.argvs, strings.Join(args, " "))
	b.mu.Unlock()
	if n == 1 {
		close(b.started)
		select {
		case <-b.release:
		case <-ctx.Done():
			return nil, -1, ctx.Err()
		}
	}
	return []byte(b.out), b.exit, b.err
}

func TestTrackerProbeDoesNotHoldTheModuleLockAcrossSubprocess(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	br := &blockingCallRunner{started: started, release: release, out: string(trackerFixture(t))}
	m := New(Options{Runner: br, LookPath: found, StateDir: t.TempDir()})
	m.SetFound(core.Found{Bin: "/fake/lambe"})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})

	type readResult struct {
		v   View
		err error
	}
	first := make(chan readResult, 1)
	go func() {
		v, err := m.Read(context.Background())
		first <- readResult{v, err}
	}()
	<-started

	// While status -json is blocked, a second read must neither wait for it nor spawn another.
	second := make(chan readResult, 1)
	go func() {
		v, err := m.Read(context.Background())
		second <- readResult{v, err}
	}()
	select {
	case r := <-second:
		if !errors.Is(r.err, ErrNoDaemon) {
			t.Fatalf("concurrent read while probing = %+v, %v; want ErrNoDaemon", r.v, r.err)
		}
	case <-time.After(time.Second):
		t.Fatal("a concurrent Read blocked while status -json was in flight")
	}

	// The view path/start hint must also be answerable while the subprocess runs.
	hint := make(chan string, 1)
	go func() { hint <- m.StartHint() }()
	select {
	case h := <-hint:
		if !strings.Contains(h, "lambe run") {
			t.Fatalf("hint = %q", h)
		}
	case <-time.After(time.Second):
		t.Fatal("StartHint blocked while status -json was in flight")
	}
	if got := br.calls.Load(); got != 1 {
		t.Fatalf("status -json ran %d times while in flight, want 1", got)
	}

	close(release)
	select {
	case r := <-first:
		if r.err != nil || r.v.Source != SourceTracker {
			t.Fatalf("first read = %+v, %v", r.v, r.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first Read never returned after release")
	}
	if got := br.calls.Load(); got != 1 {
		t.Fatalf("status -json ran %d times, want 1", got)
	}
}

func TestTrackerFailuresAreCachedForTrackerTTL(t *testing.T) {
	cases := map[string]result{
		"exit 1":          {exit: 1},
		"runner error":    {err: errors.New("boom")},
		"unreadable body": {out: "oops"},
		"bad schema":      {out: `{"schema_version":2,"runs":[]}`},
		"trailing data":   {out: string(trackerFixture(t)) + `{"x":1}`},
	}
	for name, failure := range cases {
		t.Run(name, func(t *testing.T) {
			now := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
			f := &fakeRunner{resp: map[string]result{"status -json": failure}}
			m := degradedModule(t, f, Options{Now: func() time.Time { return now }})
			count := func() (n int) {
				for _, c := range f.calls {
					if strings.HasSuffix(c, "status -json") {
						n++
					}
				}
				return
			}
			for i := 0; i < 2; i++ {
				if _, err := m.Read(context.Background()); !errors.Is(err, ErrNoDaemon) {
					t.Fatalf("read %d: want ErrNoDaemon, got %v", i, err)
				}
			}
			if got := count(); got != 1 {
				t.Fatalf("cached failure spawned status -json %d times, want 1: %v", got, f.calls)
			}
			now = now.Add(trackerTTL + time.Second)
			f.resp["status -json"] = result{out: string(trackerFixture(t))}
			v, err := m.Read(context.Background())
			if err != nil || v.Source != SourceTracker || count() != 2 {
				t.Fatalf("after TTL: view=%+v err=%v calls=%d", v, err, count())
			}
		})
	}
}

func TestStateDirProbeDoesNotHoldTheModuleLockAcrossSubprocess(t *testing.T) {
	t.Setenv("LAMBE_STATE_DIR", t.TempDir())
	wantDefault := DefaultStateDir()
	dir := t.TempDir()
	started, release := make(chan struct{}), make(chan struct{})
	br := &blockingCallRunner{started: started, release: release, out: fmt.Sprintf(`{"state_dir":%q}`, dir)}
	m := New(Options{Runner: br, LookPath: found})
	m.SetFound(core.Found{Bin: "/fake/lambe"})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})

	first := make(chan string, 1)
	go func() { first <- m.stateDir(context.Background()) }()
	<-started

	// A concurrent lookup must return promptly (the fallback) and not spawn a second command.
	second := make(chan string, 1)
	go func() { second <- m.stateDir(context.Background()) }()
	select {
	case got := <-second:
		if got != wantDefault {
			t.Fatalf("concurrent stateDir = %q, want fallback %q", got, wantDefault)
		}
	case <-time.After(time.Second):
		t.Fatal("a concurrent stateDir blocked while state-dir -json was in flight")
	}

	hint := make(chan string, 1)
	go func() { hint <- m.StartHint() }()
	select {
	case <-hint:
	case <-time.After(time.Second):
		t.Fatal("StartHint blocked while state-dir -json was in flight")
	}
	if got := br.calls.Load(); got != 1 {
		t.Fatalf("state-dir ran %d times while in flight, want 1", got)
	}

	close(release)
	select {
	case got := <-first:
		if got != dir {
			t.Fatalf("first stateDir = %q, want %q", got, dir)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first stateDir never returned after release")
	}
	if got := br.calls.Load(); got != 1 {
		t.Fatalf("state-dir ran %d times, want 1", got)
	}
}

func TestStateDirRetriesAfterAnIndefiniteFailure(t *testing.T) {
	t.Setenv("LAMBE_STATE_DIR", t.TempDir())
	wantDefault := DefaultStateDir()
	dir := t.TempDir()
	f := &fakeRunner{resp: map[string]result{
		"version --json":  {out: versionOK},
		"state-dir -json": {err: fmt.Errorf("%w after 1s", core.ErrTimedOut)},
	}}
	m := newModule(f, Options{})
	m.Detect(context.Background())
	if got := m.stateDir(context.Background()); got != wantDefault {
		t.Fatalf("timed-out stateDir = %q, want fallback %q", got, wantDefault)
	}
	f.resp["state-dir -json"] = result{out: fmt.Sprintf(`{"state_dir":%q}`, dir)}
	if got := m.stateDir(context.Background()); got != dir {
		t.Fatalf("stateDir after an indefinite failure = %q, want %q (tried must not be set)", got, dir)
	}
	n := 0
	for _, c := range f.calls {
		if strings.HasSuffix(c, "state-dir -json") {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("state-dir ran %d times, want 2: %v", n, f.calls)
	}
}

func TestStateDirDefiniteFailureIsNotRetried(t *testing.T) {
	t.Setenv("LAMBE_STATE_DIR", t.TempDir())
	wantDefault := DefaultStateDir()
	f := &fakeRunner{resp: map[string]result{
		"version --json":  {out: versionOK},
		"state-dir -json": {exit: 2},
	}}
	m := newModule(f, Options{})
	m.Detect(context.Background())
	for i := 0; i < 2; i++ {
		if got := m.stateDir(context.Background()); got != wantDefault {
			t.Fatalf("stateDir = %q, want fallback %q", got, wantDefault)
		}
	}
	n := 0
	for _, c := range f.calls {
		if strings.HasSuffix(c, "state-dir -json") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("a definite non-zero answer ran %d times, want 1: %v", n, f.calls)
	}
}
