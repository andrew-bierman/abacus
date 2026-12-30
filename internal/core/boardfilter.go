package core

import (
	"time"

	"github.com/andrew-bierman/abacus/internal/query"
)

// Filter keeps the Board's reading order and channel directory. A matching
// latest reply brings its parent thread into view, just like global search.
func (r BoardReport) Filter(q query.Query, now time.Time) BoardReport {
	if q.Empty() {
		return r
	}
	m := q.Compile(now)
	docs := BoardSearchDocs(r)
	matches := make(map[string]bool, len(docs))
	for i := range docs {
		doc := &docs[i]
		doc.prepare()
		if m.Match(doc) {
			id := doc.ID
			if doc.Target != "" {
				id = doc.Target
			}
			matches[id] = true
		}
	}
	out := r
	out.Threads, out.Tasks = nil, nil
	for _, thread := range r.Threads {
		if matches["t:"+thread.Root.ID] {
			out.Threads = append(out.Threads, thread)
		}
	}
	for _, task := range r.Tasks {
		if matches["k:"+task.ID] {
			out.Tasks = append(out.Tasks, task)
		}
	}
	return out
}
