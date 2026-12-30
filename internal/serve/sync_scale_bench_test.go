package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

type bigTracker struct {
	*modtest.Fake
	snap core.TaskSnapshot
	n    int
}

func (b *bigTracker) Tasks(context.Context) (core.TasksReport, error) { return core.TasksReport{}, nil }
func (b *bigTracker) Snapshot(context.Context) (core.TaskSnapshot, error) {
	b.n++
	return b.snap, nil
}
func (b *bigTracker) Fingerprint(context.Context) (string, error) { return "same", nil }

// BenchmarkSinceUnchanged is a poll that finds nothing new, without what the tracker's own tool costs.
func BenchmarkSinceUnchanged(b *testing.B) {
	for _, n := range []int{5000, 20000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			tr := &bigTracker{Fake: &modtest.Fake{IDStr: "big", Det: core.Detection{State: core.Ready}}}
			for i := range n {
				tr.snap.Issues = append(tr.snap.Issues, core.TaskIssue{ID: fmt.Sprintf("t-%d", i), Title: "a task with a title", Status: "open"})
			}
			e := newEngine(Config{Build: func() *core.Registry { return core.NewRegistry(tr) }}.withDefaults(), func(core.ServeNotice) bool { return true })
			e.prepDone.Store(true)
			ask := func(fp string) core.TasksSince {
				r, err := e.tasksSince(context.Background(), json.RawMessage(`{"fingerprint":"`+fp+`"}`))
				if err != nil {
					b.Fatal(err)
				}
				return r.(core.TasksSince)
			}
			fp := ask("").Fingerprint
			reads := tr.n
			b.ReportAllocs()
			b.ResetTimer()
			rows := 0
			for i := 0; i < b.N; i++ {
				rows += len(ask(fp).Rows)
			}
			b.ReportMetric(float64(rows)/float64(b.N), "rows/op")
			b.ReportMetric(float64(tr.n-reads)/float64(b.N), "reads/op")
		})
	}
}

// BenchmarkSinceOneEdit is the refetch after one task of a big tracker was edited, with the size of the answer.
func BenchmarkSinceOneEdit(b *testing.B) {
	for _, n := range []int{5000, 20000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			tr, ask := sinceOver(b, n)
			fp := ask("").Fingerprint
			b.ReportAllocs()
			b.ResetTimer()
			rows, size := 0, 0
			for i := 0; i < b.N; i++ {
				tr.edit(0, fmt.Sprint("edit ", i))
				got := ask(fp)
				out, err := core.ReportJSONCompact(got, false)
				if err != nil {
					b.Fatal(err)
				}
				fp, rows, size = got.Fingerprint, rows+len(got.Rows), size+len(out)
			}
			b.ReportMetric(float64(rows)/float64(b.N), "rows/op")
			b.ReportMetric(float64(size)/float64(b.N), "answer-B/op")
		})
	}
}
