package cli_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

// timeoutBd creates the workspace and records the remaining deadline of the contexts it is
// called with, so the test can tell planning (cliTimeout) from applying (setupStepTimeout).
type timeoutBd struct {
	*modtest.Fake
	ws  string
	mu  sync.Mutex
	ran int

	guideRemaining []time.Duration
	applyRemaining []time.Duration
}

func (b *timeoutBd) Domain() core.DomainID { return core.DomainTasks }

func (b *timeoutBd) Guide(ctx context.Context) *core.Guide {
	b.mu.Lock()
	b.guideRemaining = append(b.guideRemaining, remaining(ctx))
	b.mu.Unlock()
	if core.HasOwnTracker(b.ws) {
		return nil
	}
	return &core.Guide{Domain: core.DomainTasks, Step: core.StepWorkspace, Message: "No tracker here", Action: "create it"}
}

func (b *timeoutBd) TrackerDir() string { return "" }
func (b *timeoutBd) InitDir() string    { return b.ws }
func (b *timeoutBd) BuildTaskArgv(core.TaskChange) ([]string, error) {
	return []string{"bd", "init"}, nil
}

func (b *timeoutBd) RunTask(ctx context.Context, _ []string) (core.TaskResult, error) {
	b.mu.Lock()
	b.ran++
	b.applyRemaining = append(b.applyRemaining, remaining(ctx))
	b.mu.Unlock()
	if err := os.MkdirAll(filepath.Join(b.ws, ".beads"), 0o755); err != nil {
		return core.TaskResult{}, err
	}
	return core.TaskResult{Status: "initialized"}, os.WriteFile(filepath.Join(b.ws, ".beads", "metadata.json"), []byte("{}"), 0o600)
}

type timeoutLambe struct {
	*modtest.Fake
	mu  sync.Mutex
	ran int

	guideRemaining []time.Duration
	applyRemaining []time.Duration
}

func (*timeoutLambe) Domain() core.DomainID { return core.DomainQueues }

func (l *timeoutLambe) Guide(ctx context.Context) *core.Guide {
	l.mu.Lock()
	l.guideRemaining = append(l.guideRemaining, remaining(ctx))
	l.mu.Unlock()
	if l.ranCount() > 0 {
		return nil
	}
	return &core.Guide{Domain: core.DomainQueues, Step: core.StepQueues, Message: "Queues need a supervisor config", Action: "set up"}
}

func (l *timeoutLambe) ranCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.ran
}

func (*timeoutLambe) BuildInitArgv(cfg string) ([]string, error) {
	return []string{"lambe", "init", "-config", cfg}, nil
}

func (l *timeoutLambe) RunInit(ctx context.Context, _, cfg string) error {
	l.mu.Lock()
	l.ran++
	l.applyRemaining = append(l.applyRemaining, remaining(ctx))
	l.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
		return err
	}
	return os.WriteFile(cfg, []byte("x"), 0o600)
}

func remaining(ctx context.Context) time.Duration {
	dl, ok := ctx.Deadline()
	if !ok {
		return -1
	}
	return time.Until(dl)
}

// isolateSetupEnv keeps setup's discovery away from the developer's real home, app home and
// project roots so an existing tracker cannot change the plan under test.
func isolateSetupEnv(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(core.HomeEnv, filepath.Join(home, ".abacus"))
	t.Setenv("ABACUS_ROOTS", t.TempDir())
}

func runTimedSetup(t *testing.T, args ...string) (code int, out string, bd *timeoutBd, lambe *timeoutLambe) {
	t.Helper()
	isolateSetupEnv(t)
	root := t.TempDir()
	t.Chdir(t.TempDir())
	bd = &timeoutBd{Fake: ready("bd"), ws: filepath.Join(root, "ws")}
	lambe = &timeoutLambe{Fake: ready("lambe")}
	au := &memAudit{}
	var o, e bytes.Buffer
	cfg := core.ConfigStore{Path: filepath.Join(root, "c", "config.json")}
	code = cli.Run(append([]string{"setup", "--json"}, args...), cli.Deps{Out: &o, Err: &e, Version: "t", Config: cfg, Audit: au,
		Build: func(cli.Options) *core.Registry { return core.NewRegistry(bd, lambe) },
		Setup: func(entries []core.Entry) *core.Setup {
			return core.NewSetup(entries, core.SetupOptions{Config: cfg, Workspace: bd.ws, LambeConfig: filepath.Join(root, "c", "lambe.yaml"), Audit: au})
		}})
	return code, o.String(), bd, lambe
}

// setup --yes must keep the planning timeout short while giving each applied step (bd init and
// lambe init) a fresh per-step deadline of at least 60s, so a slow init is not cancelled by
// cliTimeout (30s).
func TestSetupYesGivesEachAppliedStepATimeoutOfAtLeast60s(t *testing.T) {
	code, out, bd, lambe := runTimedSetup(t, "--yes")
	if code != 0 || bd.ran != 1 || lambe.ranCount() != 1 {
		t.Fatalf("code=%d bd=%d lambe=%d\n%s", code, bd.ran, lambe.ranCount(), out)
	}
	for _, r := range bd.applyRemaining {
		if r < 60*time.Second {
			t.Errorf("bd init step context deadline is %s away, want >=60s", r)
		}
	}
	if len(bd.applyRemaining) != 1 {
		t.Errorf("bd init ran %d times, want 1", len(bd.applyRemaining))
	}
	for _, r := range lambe.applyRemaining {
		if r < 60*time.Second {
			t.Errorf("lambe init step context deadline is %s away, want >=60s", r)
		}
	}
	if len(lambe.applyRemaining) != 1 {
		t.Errorf("lambe init ran %d times, want 1", len(lambe.applyRemaining))
	}
	// The first Guide call is the report's planning pass: it must stay under cliTimeout (30s).
	// A Guide called from Apply (the precondition re-check) uses the step context instead.
	if len(bd.guideRemaining) == 0 || len(lambe.guideRemaining) == 0 {
		t.Fatal("planning was not observed")
	}
	if r := bd.guideRemaining[0]; r <= 0 || r > 30*time.Second {
		t.Errorf("bd planning context deadline is %s away, want >0 and <=30s", r)
	}
	if r := lambe.guideRemaining[0]; r <= 0 || r > 30*time.Second {
		t.Errorf("lambe planning context deadline is %s away, want >0 and <=30s", r)
	}
}

// timedRepairBd is a Tasks provider whose repair step records the apply context deadline.
type timedRepairBd struct {
	*modtest.Fake
	dir string
	mu  sync.Mutex
	ran int

	applyRemaining []time.Duration
}

func (b *timedRepairBd) Domain() core.DomainID { return core.DomainTasks }

func (b *timedRepairBd) Guide(context.Context) *core.Guide {
	return &core.Guide{Domain: core.DomainTasks, Step: core.StepRepair, Message: "Your fleet workspace was only partly created", Action: "repair it"}
}

func (b *timedRepairBd) TrackerDir() string { return "" }
func (b *timedRepairBd) InitDir() string    { return b.dir }

func (b *timedRepairBd) BuildTaskArgv(core.TaskChange) ([]string, error) {
	return []string{"bd", "init"}, nil
}

func (b *timedRepairBd) RunTask(ctx context.Context, _ []string) (core.TaskResult, error) {
	b.mu.Lock()
	b.ran++
	b.applyRemaining = append(b.applyRemaining, remaining(ctx))
	b.mu.Unlock()
	return core.TaskResult{Status: "initialized"}, nil
}

func TestSetupRepairYesGivesBdInitATimeoutOfAtLeast60s(t *testing.T) {
	isolateSetupEnv(t)
	t.Chdir(t.TempDir())
	ws := halfWorkspace(t)
	bd := &timedRepairBd{Fake: ready("bd"), dir: ws}
	au := &memAudit{}
	var o, e bytes.Buffer
	code := cli.Run([]string{"setup", "--repair", "--yes"}, cli.Deps{Out: &o, Err: &e, Version: "test", Audit: au,
		Build: func(cli.Options) *core.Registry { return core.NewRegistry(bd) },
		Setup: func(entries []core.Entry) *core.Setup {
			return core.NewSetup(entries, core.SetupOptions{Workspace: ws, Audit: au})
		}})
	if code != 0 || bd.ran != 1 {
		t.Fatalf("code=%d runs=%d\n%s%s", code, bd.ran, o.String(), e.String())
	}
	if len(bd.applyRemaining) != 1 || bd.applyRemaining[0] < 60*time.Second {
		t.Fatalf("repair init step context deadline is %v, want one call with >=60s", bd.applyRemaining)
	}
}
