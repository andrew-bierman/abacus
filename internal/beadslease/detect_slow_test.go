package beadslease

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

type slowRun struct {
	wait  time.Duration
	calls int
}

func (s *slowRun) Run(ctx context.Context, _ string, _ ...string) ([]byte, int, error) {
	s.calls++
	select {
	case <-time.After(s.wait):
		return []byte(`{"version":"0.9.0","api_version":1}`), 0, nil
	case <-ctx.Done():
		return nil, -1, core.ErrCanceled
	}
}

// The registry's longer try of a slow tool is not cut short by the module's own limit, and a try that does run out
// says so instead of asking a dead context for the legacy version.
func TestTheLongerDetectionTryIsNotCutShort(t *testing.T) {
	r := &slowRun{wait: 100 * time.Millisecond}
	m := New(Options{LookPath: func(string) (string, error) { return "/fake/beads-lease", nil }, Runner: r, Timeout: 20 * time.Millisecond})
	if d := m.Detect(context.Background()); d.State != core.Broken || !strings.Contains(d.Detail, "too long") || r.calls != 1 {
		t.Fatalf("the usual try: %+v after %d calls", d, r.calls)
	}
	if d := m.Detect(core.WithExecTimeout(context.Background(), 5*time.Second)); d.State != core.Ready {
		t.Fatalf("the longer try: %+v", d)
	}
}
