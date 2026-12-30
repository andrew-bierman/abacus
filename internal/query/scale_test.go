package query

import (
	"fmt"
	"testing"
	"time"
)

func scaleDocs(n int) []doc {
	out := make([]doc, n)
	for i := range out {
		out[i] = task(fmt.Sprintf("ab-%05d", i), fmt.Sprintf("Task %d about renewal", i), "open", i%5, "bot-scheduler-01", "core")
		out[i].vals["updated"] = Value{Time: time.Unix(int64(i), 0), HasTime: true}
	}
	return out
}

func BenchmarkMatch20k(b *testing.B) {
	docs := scaleDocs(20_000)
	now := time.Unix(1_000_000, 0)
	for _, s := range []string{"renewal", "rnw", "status:open priority:<=2", "updated>7d", "updated>2026-11-01", "renewal status:open,blocked !label:x updated<1h"} {
		q, err := Parse(s)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(s, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				for i := range docs {
					q.Match(docs[i], now)
				}
			}
		})
		m := q.Compile(now)
		b.Run("compiled/"+s, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				for i := range docs {
					m.Match(docs[i])
				}
			}
		})
	}
}

type countingDoc struct {
	doc
	texts int
}

func (d *countingDoc) Text() []string { d.texts++; return d.text }

type indexedDoc struct {
	doc
}

func (d *indexedDoc) TextCount() int      { return len(d.text) }
func (d *indexedDoc) TextAt(i int) string { return d.text[i] }

// Match runs for every document on every typed character, so field predicates and ASCII free-text
// queries allocate nothing, and the searched text, which a document may build when asked, is asked
// for once whatever the words.
func TestMatchCostPerDocument(t *testing.T) {
	q, err := Parse("status:open,blocked !label:x !label:y priority:<=2 updated<1h updated>90d status:closed")
	if err != nil {
		t.Fatal(err)
	}
	td := task("ab-1", "Renewal Heartbeat", "Open", 1, "", "Core")
	td.vals["updated"] = Value{Time: now.Add(-24 * time.Hour), HasTime: true}
	var d Doc = td
	if !q.Match(d, now) {
		t.Fatal("the document satisfies every predicate")
	}
	if n := testing.AllocsPerRun(100, func() { q.Match(d, now) }); n != 0 {
		t.Errorf("%v allocations to match one document, want none", n)
	}
	cm := q.Compile(now)
	if !cm.Match(d) {
		t.Fatal("compiled matcher should satisfy every predicate")
	}
	if n := testing.AllocsPerRun(100, func() { cm.Match(d) }); n != 0 {
		t.Errorf("%v allocations for compiled predicate match, want none", n)
	}

	words, err := Parse(`a renewal "renewal heartbeat" ab ren title:HEARTBEAT id:AB-1`)
	if err != nil {
		t.Fatal(err)
	}
	c := &countingDoc{doc: td}
	if !words.Match(c, now) || c.texts != 1 {
		t.Errorf("the text of a document was asked for %d times, want once", c.texts)
	}
	if n := testing.AllocsPerRun(100, func() { words.Match(d, now) }); n != 0 {
		t.Errorf("%v allocations to match words+predicates on one document, want none", n)
	}
	wm := words.Compile(now)
	var idoc Doc = &indexedDoc{doc: td}
	if !wm.Match(idoc) {
		t.Fatal("compiled matcher should match TextFields doc")
	}
	if n := testing.AllocsPerRun(100, func() { wm.Match(idoc) }); n != 0 {
		t.Errorf("%v allocations for compiled TextFields match, want none", n)
	}
}
