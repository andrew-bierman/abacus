package taskview

import (
	"context"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

type panicSource struct{ *modtest.Fake }

func (panicSource) Snapshot(context.Context) (core.TaskSnapshot, error) { panic("bug") }

// A panic in a tracker read is that feed's reason, not the end of the process.
func TestAPanicInOneSearchFeedIsItsReason(t *testing.T) {
	en := []core.Entry{{Module: panicSource{&modtest.Fake{IDStr: "a"}}, Detection: core.Detection{State: core.Ready}}}
	f := ReadSearchFeeds(context.Background(), en, time.Now(), []core.DomainID{core.DomainTasks})
	if len(f) != 1 || f[0].State != core.SearchDegraded || f[0].Reason == "" {
		t.Fatalf("%+v", f)
	}
}
