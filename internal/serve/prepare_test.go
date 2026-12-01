package serve

import (
	"context"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
	"github.com/andrew-bierman/abacus/internal/embedtools/embedtest"
)

type bdMod struct{ *modtest.Fake }

func (bdMod) Detect(context.Context) core.Detection {
	if _, why := core.LocateFound("bd", "", nil); why != "" {
		return core.Detection{State: core.Absent, Detail: why}
	}
	return core.Detection{State: core.Ready}
}

type slowWr struct{ io.Writer }

func (s slowWr) Write(p []byte) (int, error) {
	time.Sleep(400 * time.Millisecond)
	return s.Writer.Write(p)
}

// First run: a request is told "preparing" quickly, nothing queues behind the unpacking, and a
// notification says when the tools are ready, after which the same request answers for real.
func TestFirstRunAnswersPreparingAtOnceAndNotifiesWhenReady(t *testing.T) {
	t.Cleanup(core.SetEmbeddedForTest(embedtest.Standard().FS))
	t.Setenv(core.ToolsDirEnv, t.TempDir()+"/tools")
	t.Cleanup(core.SetExtractWriterForTest(func(w io.Writer) io.Writer { return slowWr{w} }))
	old := prepGrace
	prepGrace = 50 * time.Millisecond
	t.Cleanup(func() { prepGrace = old })
	var notes atomic.Int32
	ready := make(chan struct{})
	var once sync.Once
	e := newEngine(Config{EntryTTL: time.Minute, Build: func() *core.Registry {
		return core.NewRegistry(bdMod{&modtest.Fake{IDStr: "bd"}})
	}}, func(n core.ServeNotice) bool {
		if n.Topic == "engine" {
			notes.Add(1)
			once.Do(func() { close(ready) })
		}
		return true
	})
	start := time.Now()
	en := e.entries(context.Background())
	if time.Since(start) > 300*time.Millisecond || en[0].Detection.State != core.Preparing {
		t.Fatalf("want preparing at once, got %+v after %v", en[0].Detection, time.Since(start))
	}
	// Another request is not queued behind the unpacking (it holds no engine lock).
	got := make(chan struct{})
	go func() { e.invalidate(); e.entries(context.Background()); close(got) }()
	select {
	case <-got:
	case <-time.After(300 * time.Millisecond):
		t.Fatal("a second request queued behind the unpacking")
	}
	select {
	case <-ready:
	case <-time.After(20 * time.Second):
		t.Fatal("no notification when the tools were ready")
	}
	if en := e.entries(context.Background()); en[0].Detection.State != core.Ready {
		t.Fatalf("after the notification the answer is real: %+v", en[0].Detection)
	}
}
