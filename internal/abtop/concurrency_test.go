package abtop

import (
	"bytes"
	"sync"
	"testing"

	"github.com/andrew-bierman/abacus/internal/rex"
)

func TestSessionsReportConcurrentBuildAndRender(t *testing.T) {
	snap, ok := rex.ParseTriage([]byte(sampleTriage))
	if !ok {
		t.Fatal("sample triage did not parse")
	}
	res := rex.TriageResult{State: rex.TriageAvailable, Snapshot: &snap}
	var canonical bytes.Buffer
	RenderSessionsText(&canonical, NewSessionsReport(res))
	want := canonical.String()

	var wg sync.WaitGroup
	errs := make(chan string, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				rep := NewSessionsReport(res)
				if len(rep.NeedsYou) != 1 || len(rep.Working) != 1 || len(rep.Quiet) != 1 {
					errs <- "concurrent report buckets diverged"
					return
				}
				var b bytes.Buffer
				RenderSessionsText(&b, rep)
				if b.String() != want {
					errs <- "concurrent report rendering diverged"
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatal(msg)
	}
}
