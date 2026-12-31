package cli

import (
	"context"
	"time"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

type locator struct{ *modtest.Fake }

func (l locator) Detect(context.Context) core.Detection {
	time.Sleep(50 * time.Millisecond) // detection itself needs part of the command's budget
	if _, why := core.LocateFound("bd", "", nil); why != "" {
		return core.Detection{State: core.Absent, Detail: why}
	}
	return core.Detection{State: core.Ready}
}

// Every command that detects gets the same first-run path: unpacking is not part of its deadline.
func TestDetectFindsAnInstalledAddon(t *testing.T) {
	t.Setenv(core.ToolsDirEnv, t.TempDir()+"/tools")
	if _, err := core.InstallTestAddon("bd", "#!/bin/sh\necho ok\n"); err != nil {
		t.Fatal(err)
	}
	d := Deps{Build: func(Options) *core.Registry { return core.NewRegistry(locator{&modtest.Fake{IDStr: "bd"}}) }}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond) // shorter than the unpack
	defer cancel()
	if got := d.detect(ctx, Options{})[0].Detection.State; got != core.Ready {
		t.Fatalf("state %s: installed add-on must be found", got)
	}
}

func TestDetectStillHonorsACanceledCommand(t *testing.T) {
	d := Deps{Build: func(Options) *core.Registry { return core.NewRegistry(locator{&modtest.Fake{IDStr: "x"}}) }}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	cancel()
	done := make(chan struct{})
	go func() { d.detect(ctx, Options{}); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a canceled command must not keep detecting")
	}
}
