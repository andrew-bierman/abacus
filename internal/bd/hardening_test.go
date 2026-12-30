package bd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// sleeper is a real program that outlives any deadline a test sets: the stand-in for a bd that hangs.
func sleeper(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	bin := filepath.Join(t.TempDir(), "bd")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// The module's own deadline is shorter than the real runner's, so the runner reports a cancel: a read
// that ran out of time must still be called a timeout.
func TestAReadCutOffByTheModulesDeadlineIsATimeout(t *testing.T) {
	bin := sleeper(t)
	m := New(Options{Bin: bin, Dir: trackerDir(t), Timeout: 300 * time.Millisecond})
	m.SetFound(core.Found{Bin: bin})
	_, _, _, err := m.readSplit(context.Background(), m.TrackerDir(), readStatus)
	if !errors.Is(err, core.ErrTimedOut) || errors.Is(err, core.ErrCanceled) {
		t.Fatalf("read: %v", err)
	}
	if _, err := m.Tasks(context.Background()); err == nil || err.Error() != "bd timed out reading the tracker" {
		t.Errorf("tasks: %v", err)
	}
	if _, err := m.History(context.Background(), "tt-1", 5); !errors.Is(err, core.ErrTimedOut) || !strings.Contains(err.Error(), "bd history timed out") {
		t.Errorf("history: %v", err)
	}
}

// cutOff answers the way core.ExecRunner does when the context it was handed ends first.
type cutOff struct{ calls atomic.Int32 }

func (c *cutOff) Run(ctx context.Context, _ string, _ ...string) ([]byte, int, error) {
	c.calls.Add(1)
	<-ctx.Done()
	return nil, -1, fmt.Errorf("%w: %w", core.ErrCanceled, ctx.Err())
}

// The export has its own, longer deadline, and the same rule: running out of it is a timeout.
func TestAnExportCutOffByItsOwnDeadlineIsATimeout(t *testing.T) {
	r := &cutOff{}
	m := New(Options{Runner: r, LookPath: found, Dir: trackerDir(t)})
	m.SetFound(core.Found{Bin: "/fake/bd"})
	m.exportWait = time.Nanosecond
	_, err := m.Export(context.Background())
	if r.calls.Load() != 1 || !errors.Is(err, core.ErrTimedOut) || !strings.Contains(err.Error(), "bd timed out exporting the tracker") {
		t.Fatalf("calls=%d err=%v", r.calls.Load(), err)
	}
}

// A caller that gave up is not a slow bd: its cancel, and its own deadline, stay a cancel.
func TestACallersCancelIsNotATimeout(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancel2 := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel2()
	for name, ctx := range map[string]context.Context{"canceled": canceled, "caller deadline": expired} {
		m := New(Options{Runner: &cutOff{}, LookPath: found, Dir: trackerDir(t)})
		m.SetFound(core.Found{Bin: "/fake/bd"})
		if _, _, _, err := m.readSplit(ctx, m.TrackerDir(), readStatus); !errors.Is(err, core.ErrCanceled) || errors.Is(err, core.ErrTimedOut) {
			t.Errorf("%s read: %v", name, err)
		}
		if _, err := m.Tasks(ctx); err == nil || strings.Contains(err.Error(), "timed out") || !strings.Contains(err.Error(), "canceled") {
			t.Errorf("%s tasks: %v", name, err)
		}
		if _, err := m.Export(ctx); err == nil || errors.Is(err, core.ErrTimedOut) || !strings.Contains(err.Error(), "canceled") {
			t.Errorf("%s export: %v", name, err)
		}
	}
}

// waitRunner is a bd init that starts only once the readers are running, and leaves a tracker behind.
type waitRunner struct {
	dir     string
	started <-chan struct{}
}

func (w waitRunner) Run(context.Context, string, ...string) ([]byte, int, error) {
	<-w.started
	_ = os.MkdirAll(filepath.Join(w.dir, ".beads"), 0o755)
	_ = os.WriteFile(filepath.Join(w.dir, ".beads", "metadata.json"), []byte("{}"), 0o600)
	return nil, 0, nil
}

// A confirmed init re-points the module while the front-end keeps reading it from other goroutines.
// Meaningful under -race: nothing orders the reads below against the init's writes but the module's lock.
func TestInitRePointsTheModuleUnderConcurrentReads(t *testing.T) {
	t.Chdir(t.TempDir()) // no tracker here, so Guide gets as far as the workspace
	ws := filepath.Join(t.TempDir(), "workspace")
	started, enough, stop := make(chan struct{}), make(chan struct{}), make(chan struct{})
	m := New(Options{InitDir: ws, LookPath: found, InitRunner: func(dir string) core.Runner { return waitRunner{dir: dir, started: started} }})
	m.SetFound(core.Found{Bin: "/fake/bd"})
	argv, err := m.BuildTaskArgv(core.TaskChange{Op: core.TaskInit, Dir: ws})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			_ = m.Guide(context.Background())
			_ = m.InitDir()
			_ = m.TrackerDir()
			_ = m.SourceFor(core.Project{Dir: ws, Name: "ws"})
			switch i {
			case 1:
				close(started)
			case 500:
				close(enough)
			}
		}
	}()
	res, err := m.RunTask(context.Background(), argv)
	<-enough
	close(stop)
	wg.Wait()
	if err != nil || res.Status != "initialized" {
		t.Fatalf("%+v %v", res, err)
	}
	if m.TrackerDir() != ws || m.InitDir() != "" || m.Guide(context.Background()) != nil {
		t.Fatalf("after init: tracker=%q init=%q", m.TrackerDir(), m.InitDir())
	}
}

// halfInit is a bd init that fails after it started writing.
type halfInit struct{ dir string }

func (h halfInit) Run(context.Context, string, ...string) ([]byte, int, error) {
	_ = os.MkdirAll(filepath.Join(h.dir, ".beads"), 0o755)
	_ = os.WriteFile(filepath.Join(h.dir, ".beads", "metadata.json"), []byte("{}"), 0o600)
	return nil, 1, nil
}

// "Nothing was set up" is only said when that is known: a killed init, or one that failed after leaving
// files, may have set something up.
func TestAFailedInitThatMayHaveWrittenIsUnknown(t *testing.T) {
	m, ref, ws := initModule(t, &dirRunner{exit: -1}, func(string) error { t.Error("config must not be saved"); return nil })
	argv, _ := m.BuildTaskArgv(core.TaskChange{Op: core.TaskInit, Dir: ws})
	_, err := m.RunTask(context.Background(), argv)
	if !errors.Is(err, core.ErrOutcomeUnknown) || !strings.Contains(err.Error(), ws) || strings.Contains(err.Error(), "nothing was set up") || ref.Dir() != "" {
		t.Errorf("killed: %v ref=%q", err, ref.Dir())
	}

	m, ref, ws = initModule(t, &dirRunner{}, func(string) error { t.Error("config must not be saved"); return nil })
	m.o.InitRunner = func(dir string) core.Runner { return halfInit{dir} }
	argv, _ = m.BuildTaskArgv(core.TaskChange{Op: core.TaskInit, Dir: ws})
	_, err = m.RunTask(context.Background(), argv)
	if !errors.Is(err, core.ErrOutcomeUnknown) || !strings.Contains(err.Error(), ws) || strings.Contains(err.Error(), "nothing was set up") || ref.Dir() != "" {
		t.Errorf("failed after writing: %v ref=%q", err, ref.Dir())
	}

	// a plain failure that left nothing behind is still exactly that
	m, _, ws = initModule(t, &dirRunner{exit: 1}, nil)
	argv, _ = m.BuildTaskArgv(core.TaskChange{Op: core.TaskInit, Dir: ws})
	if _, err = m.RunTask(context.Background(), argv); err == nil || errors.Is(err, core.ErrOutcomeUnknown) || !strings.Contains(err.Error(), "nothing was set up") {
		t.Errorf("clean failure: %v", err)
	}
}

// A plan made for the working directory's tracker is not run after the session switched to another:
// bd would write in the old tracker while the checks and the audit name the new one.
func TestAPlanBuiltBeforeATrackerSwitchIsRefused(t *testing.T) {
	a, b := trackerDir(t), trackerDir(t)
	t.Chdir(a)
	f := &fakeRun{resp: map[string]string{closeKey: issueTT1}}
	m := writeMod(f, Options{Ref: core.NewTrackerRef("")})
	argv, err := m.BuildTaskArgv(core.TaskChange{Op: core.TaskClose, ID: "tt-1"})
	if err != nil || strings.Join(argv, " ") != "bd "+closeKey {
		t.Fatalf("%q %v", argv, err)
	}
	if err := m.SetTrackerDir(b); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RunTask(context.Background(), argv); err == nil || !strings.Contains(err.Error(), "refused") || len(f.calls) != 0 {
		t.Fatalf("err=%v calls=%q", err, f.calls)
	}
	// the plan built after the switch names the tracker, and is the one that runs
	argv, err = m.BuildTaskArgv(core.TaskChange{Op: core.TaskClose, ID: "tt-1"})
	if err != nil || strings.Join(argv[:3], " ") != "bd -C "+b {
		t.Fatalf("%q %v", argv, err)
	}
	if writeAllowed([]string{"close", "tt-1", "--json"}, b) || !writeAllowed(argv[1:], b) || !writeAllowed([]string{"close", "tt-1", "--json"}, "") {
		t.Fatal("with a tracker directory set, only an argv that names it is a write")
	}
}

// An init argv replayed where no workspace is offered is refused outright, before anything is touched.
func TestAnInitWithNoWorkspaceOfferedIsRefused(t *testing.T) {
	t.Chdir(t.TempDir())
	er := &errRunner{}
	m := New(Options{LookPath: found, InitRunner: func(string) core.Runner { return er }})
	m.SetFound(core.Found{Bin: "/fake/bd"})
	_, err := m.RunTask(context.Background(), append([]string{"bd"}, initArgv...))
	if err == nil || !strings.Contains(err.Error(), "refused") || er.called {
		t.Fatalf("err=%v called=%v", err, er.called)
	}
	if _, err := m.runInit(context.Background(), initArgv); err == nil || !strings.Contains(err.Error(), "refused") || er.called {
		t.Fatalf("runInit: err=%v called=%v", err, er.called)
	}
	// and the same argv a second time, after the workspace it was built for exists
	m2, _, ws := initModule(t, &dirRunner{makeTracker: true}, nil)
	argv, _ := m2.BuildTaskArgv(core.TaskChange{Op: core.TaskInit, Dir: ws})
	if _, err := m2.RunTask(context.Background(), argv); err != nil {
		t.Fatal(err)
	}
	m2.o.InitRunner = func(string) core.Runner { return er }
	if _, err := m2.RunTask(context.Background(), argv); err == nil || !strings.Contains(err.Error(), "refused") || er.called {
		t.Fatalf("replay: err=%v called=%v", err, er.called)
	}
}

// A read of one task that failed says why in bd's words: a locked database is not a missing issue.
func TestAFailedShowOrHistorySaysWhy(t *testing.T) {
	type answer = struct {
		out, errOut string
		exit        int
	}
	dir := trackerDir(t)
	locked := answer{errOut: "Error: database is locked by another process\n", exit: 1}
	_, err := splitMod(splitRun{"show": locked}, dir).ReadTask(context.Background(), "tt-1")
	if err == nil || !strings.Contains(err.Error(), "database is locked") || strings.Contains(err.Error(), "not found") {
		t.Errorf("show, locked: %v", err)
	}
	_, err = splitMod(splitRun{"show": {out: `{"error":"schema is newer than this bd"}`, exit: 1}}, dir).ReadTask(context.Background(), "tt-1")
	if err == nil || !strings.Contains(err.Error(), "schema is newer") {
		t.Errorf("show, json error: %v", err)
	}
	for name, a := range map[string]answer{
		"silent":    {exit: 1},
		"not found": {errOut: "Error: no issue found matching \"tt-1\"\n", exit: 1},
		"json":      {out: `{"error":"issue tt-1 not found"}`, exit: 1},
	} {
		_, err := splitMod(splitRun{"show": a}, dir).ReadTask(context.Background(), "tt-1")
		if err == nil || err.Error() != "bd show exited 1: issue not found?" {
			t.Errorf("show, %s: %v", name, err)
		}
	}
	_, err = splitMod(splitRun{"history": locked}, dir).History(context.Background(), "tt-1", 5)
	if err == nil || !strings.Contains(err.Error(), "bd history exited 1") || !strings.Contains(err.Error(), "database is locked") {
		t.Errorf("history, locked: %v", err)
	}
	if _, err = splitMod(splitRun{"history": {exit: 1}}, dir).History(context.Background(), "tt-1", 5); err == nil || err.Error() != "bd history exited 1" {
		t.Errorf("history, silent: %v", err)
	}
}
