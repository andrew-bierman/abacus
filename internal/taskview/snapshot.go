// Package taskview holds the pure functions of the Tasks workspace: parsing the tracker
// snapshot, deriving blocked and ready, sorting, filtering and building the typed reports. It
// imports core and never the reverse, and it has no UI or process dependency, so the CLI, the
// TUI and any later front-end share one behavior.
package taskview

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// MaxExport bounds how much of an export is read, so a runaway tracker cannot exhaust memory.
// The graph reader applies the same ceiling.
const MaxExport = 64 << 20

// maxLine bounds one record (one issue with its comments).
const maxLine = 16 << 20

// maxWarnings bounds how many consistency warnings a snapshot lists.
const maxWarnings = 6

// ErrTooLarge is what an export over MaxExport reports instead of a parse error on its tail.
var ErrTooLarge = errors.New("the tracker export is larger than 64 MiB: too large to list")

// ErrUnreadable is a record that is not valid JSON. A listing missing records would be read as
// the whole tracker, so one bad line fails the read.
var ErrUnreadable = errors.New("the tracker export has an unreadable record")

// rawIssue is one line of `bd export` (field names verified against bd 1.3.4; see testdata/README.md).
type rawIssue struct {
	Type         string   `json:"_type"`
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Description  string   `json:"description"`
	Design       string   `json:"design"`
	Notes        string   `json:"notes"`
	Acceptance   string   `json:"acceptance_criteria"`
	Status       string   `json:"status"`
	Priority     *int     `json:"priority"`
	IssueType    string   `json:"issue_type"`
	Assignee     string   `json:"assignee"`
	CreatedAt    string   `json:"created_at"`
	UpdatedAt    string   `json:"updated_at"`
	ClosedAt     string   `json:"closed_at"`
	CloseReason  string   `json:"close_reason"`
	DeferUntil   string   `json:"defer_until"`
	Labels       []string `json:"labels"`
	Dependencies []struct {
		DependsOn string          `json:"depends_on_id"`
		Type      string          `json:"type"`
		Metadata  json.RawMessage `json:"metadata"`
	} `json:"dependencies"`
	Comments []struct {
		Author    string `json:"author"`
		Text      string `json:"text"`
		CreatedAt string `json:"created_at"`
	} `json:"comments"`
	DependencyCount *int `json:"dependency_count"`
	CommentCount    *int `json:"comment_count"`
}

// defaultPriority is bd's default, used for a record that carries none.
const defaultPriority = 2

// Parse reads a `bd export` (one JSON issue per line) into a sanitized snapshot. Records of
// another _type (memories, infrastructure) are skipped. The read fails, rather than listing a
// part of the tracker, on an unreadable record, a record without an id or an export over MaxExport.
func Parse(r io.Reader, readAt time.Time, tracker string) (core.TaskSnapshot, error) {
	snap := core.TaskSnapshot{ReadAt: readAt, Tracker: core.Sanitize(tracker)}
	br := bufio.NewReaderSize(io.LimitReader(r, MaxExport+1), 64<<10)
	rd := lineBatcher{br: br}
	seen := map[string]int{}
	var badTimes, dups int
	var issues issueList
	merge := func(res batchResult) error {
		for i := range res.items {
			it := &res.items[i]
			badTimes += it.bad
			if at, dup := seen[it.issue.ID]; dup { // the later record is the newer
				dups++
				*issues.at(at) = it.issue
			} else {
				seen[it.issue.ID] = issues.n
				issues.add(it.issue)
			}
		}
		err := res.err
		clear(res.items)
		*res.pool = res.items[:0]
		itemsPool.Put(res.pool)
		return err
	}
	first := rd.next()
	var err error
	if first.last { // a small export: decoded here, without goroutines
		err = merge(first.decode(new(rawIssue)))
	} else {
		err = parseConcurrently(&rd, first, merge)
	}
	if err != nil {
		return core.TaskSnapshot{}, err
	}
	snap.Issues = issues.join()
	if badTimes > 0 {
		snap.Warnings = append(snap.Warnings, fmt.Sprintf("%d time values could not be read", badTimes))
	}
	if dups > 0 {
		snap.Warnings = append(snap.Warnings, fmt.Sprintf("%d duplicate ids: the later record of each was used (the order of an export is not stable)", dups))
	}
	snap.Warnings = append(snap.Warnings, Consistency(snap)...)
	return snap, nil
}

// Records are decoded in batches, in parallel, and merged in file order: the result, and which error
// is reported when several records are bad, are those of reading one line at a time.
const (
	batchLines = 64
	batchBytes = 1 << 20
)

// Batch buffers are recycled: a decoded record copies its strings, so a batch's text is dead once decoded,
// and its issues are dead once merged.
var (
	arenaPool = sync.Pool{New: func() any { b := make([]byte, 0, batchBytes/4); return &b }}
	itemsPool = sync.Pool{New: func() any { b := make([]issueRec, 0, batchLines); return &b }}
)

type lineRec struct {
	n    int // 1-based line number
	text []byte
}

type issueRec struct {
	issue core.TaskIssue
	bad   int
}

type batchResult struct {
	items []issueRec
	pool  *[]issueRec // items' backing array, returned once merged
	err   error
}

// batch is a run of lines. last is set on the final batch; tail is then what ended the read (nil at a clean end).
type batch struct {
	buf  *[]byte // the arena the records' text lives in
	recs []lineRec
	last bool
	tail error
}

// lineBatcher reads an export a batch of lines at a time, enforcing the size limits as it goes.
type lineBatcher struct {
	br    *bufio.Reader
	total int64
	n     int
	line  []byte
}

func (b *lineBatcher) next() batch {
	var out batch
	ap := arenaPool.Get().(*[]byte)
	arena := (*ap)[:0]
	out.buf = ap
	size := 0
	for len(out.recs) < batchLines && size < batchBytes {
		b.n++
		var err error
		b.line, err = readLine(b.br, b.line[:0])
		b.total += int64(len(b.line))
		if b.total > MaxExport || len(b.line) > maxLine {
			out.last, out.tail = true, ErrTooLarge
			return out
		}
		if t := bytes.TrimSpace(b.line); len(t) > 0 {
			start := len(arena)
			arena = append(arena, t...)
			out.recs = append(out.recs, lineRec{n: b.n, text: arena[start:len(arena):len(arena)]})
			*out.buf = arena
			size += len(t)
		}
		if err != nil {
			out.last = true
			if !errors.Is(err, io.EOF) {
				out.tail = err
			}
			return out
		}
	}
	return out
}

// decode turns a batch into issues. The first bad record ends it, and with it the whole read.
func (b batch) decode(raw *rawIssue) batchResult {
	ip := itemsPool.Get().(*[]issueRec)
	res := batchResult{items: (*ip)[:0], pool: ip}
	defer func() {
		if b.buf != nil {
			arenaPool.Put(b.buf)
		}
	}()
	for _, rec := range b.recs {
		*raw = rawIssue{}
		if err := json.Unmarshal(rec.text, raw); err != nil {
			res.err = fmt.Errorf("%w (line %d)", ErrUnreadable, rec.n)
			return res
		}
		if raw.Type != "" && raw.Type != "issue" {
			continue
		}
		iss, bad, err := issueOf(*raw)
		if err != nil {
			res.err = fmt.Errorf("%w (line %d: %v)", ErrUnreadable, rec.n, err)
			return res
		}
		res.items = append(res.items, issueRec{iss, bad})
	}
	res.err = b.tail
	return res
}

// parseConcurrently decodes first and every batch after it on all cores, handing results to merge in order.
func parseConcurrently(rd *lineBatcher, first batch, merge func(batchResult) error) error {
	workers := max(2, runtime.GOMAXPROCS(0))
	type job struct {
		b   batch
		out chan batchResult
	}
	jobs := make(chan job)
	order := make(chan chan batchResult, workers*2)
	stop, readerDone := make(chan struct{}), make(chan struct{})
	// The reader must have left r before Parse returns, also when a bad record ends the read early.
	defer func() {
		close(stop)
		<-readerDone
	}()
	for range workers {
		go func() {
			var raw rawIssue // reused: issueOf keeps none of its slices
			for j := range jobs {
				j.out <- j.b.decode(&raw)
			}
		}()
	}
	go func() {
		defer close(readerDone)
		defer close(order)
		defer close(jobs)
		for b := first; ; b = rd.next() {
			j := job{b, make(chan batchResult, 1)}
			select {
			case jobs <- j:
			case <-stop:
				return
			}
			select {
			case order <- j.out:
			case <-stop:
				return
			}
			if b.last {
				return
			}
		}
	}()
	for out := range order {
		if err := merge(<-out); err != nil {
			return err
		}
	}
	return nil
}

// issuePage is how many issues an issueList holds in one piece.
const issuePage = 512

// issueList collects issues in pages, so that a large export is not copied each time the list grows.
type issueList struct {
	pages [][]core.TaskIssue
	n     int
}

func (l *issueList) add(it core.TaskIssue) {
	if l.n%issuePage == 0 {
		var page []core.TaskIssue // the first grows as it needs: most trackers are small
		if l.n > 0 {
			page = make([]core.TaskIssue, 0, issuePage)
		}
		l.pages = append(l.pages, page)
	}
	p := &l.pages[l.n/issuePage]
	*p = append(*p, it)
	l.n++
}

func (l *issueList) at(i int) *core.TaskIssue { return &l.pages[i/issuePage][i%issuePage] }

func (l *issueList) join() []core.TaskIssue {
	if len(l.pages) == 0 {
		return nil
	}
	all := make([]core.TaskIssue, 0, l.n)
	for _, p := range l.pages {
		all = append(all, p...)
	}
	return all
}

// readLine appends the next line, with its newline, to buf. A line past maxLine is returned cut, for the caller to refuse.
func readLine(br *bufio.Reader, buf []byte) ([]byte, error) {
	for {
		chunk, err := br.ReadSlice('\n')
		buf = append(buf, chunk...)
		if !errors.Is(err, bufio.ErrBufferFull) || len(buf) > maxLine {
			return buf, err
		}
	}
}

func issueOf(r rawIssue) (core.TaskIssue, int, error) {
	id := core.Sanitize(strings.TrimSpace(r.ID))
	if id == "" {
		return core.TaskIssue{}, 0, errors.New("a record has no id")
	}
	var bad int
	ts := func(s string) time.Time {
		if s == "" {
			return time.Time{}
		}
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			bad++
		}
		return t
	}
	it := core.TaskIssue{
		ID: id, Title: core.Sanitize(r.Title), Description: core.SanitizeText(r.Description), Design: core.SanitizeText(r.Design),
		Notes: core.SanitizeText(r.Notes), Acceptance: core.SanitizeText(r.Acceptance), Status: core.Sanitize(r.Status),
		Priority: defaultPriority, Type: core.Sanitize(r.IssueType), Assignee: core.Sanitize(r.Assignee),
		CreatedAt: ts(r.CreatedAt), UpdatedAt: ts(r.UpdatedAt), ClosedAt: ts(r.ClosedAt), DeferUntil: ts(r.DeferUntil),
		CloseReason: core.Sanitize(r.CloseReason),
	}
	if r.Priority != nil {
		it.Priority = *r.Priority
	}
	for _, l := range r.Labels {
		if l = core.Sanitize(strings.TrimSpace(l)); l != "" {
			it.Labels = append(it.Labels, l)
		}
	}
	sort.Strings(it.Labels)
	for _, d := range r.Dependencies {
		if to := core.Sanitize(strings.TrimSpace(d.DependsOn)); to != "" {
			dep := core.TaskDep{DependsOn: to, Type: core.Sanitize(d.Type)}
			if dep.Type == "waits-for" {
				dep.Gate = core.GateOf(d.Metadata)
			}
			it.Deps = append(it.Deps, dep)
		}
	}
	for _, c := range r.Comments {
		it.Comments = append(it.Comments, core.TaskComment{Author: core.Sanitize(c.Author), Text: core.SanitizeText(c.Text), CreatedAt: ts(c.CreatedAt)})
	}
	if r.DependencyCount != nil {
		it.ReportedDeps, it.HasReportedDeps = *r.DependencyCount, true
	}
	if r.CommentCount != nil {
		it.ReportedComments = *r.CommentCount
	}
	return it, bad, nil
}

// Consistency compares what each record says it holds with what was read: an export that lost
// a dependency or a comment (a truncated record) would otherwise show a task as free of blockers
// that is not. dependency_count counts the blocking dependencies only (verified against bd 1.3.4),
// and a count the tracker reports above what was read is the warning; a lower one is not, since a
// count may leave out kinds this reader keeps.
func Consistency(s core.TaskSnapshot) []string {
	var out []string
	more := 0
	warn := func(format string, a ...any) {
		if len(out) < maxWarnings {
			out = append(out, fmt.Sprintf(format, a...))
		} else {
			more++
		}
	}
	for _, it := range s.Issues {
		if it.HasReportedDeps {
			blocks := 0
			for _, d := range it.Deps {
				if d.Type == "blocks" {
					blocks++
				}
			}
			if blocks < it.ReportedDeps {
				warn("%s: %d blocking dependencies reported, %d read", it.ID, it.ReportedDeps, blocks)
			}
		}
		if len(it.Comments) < it.ReportedComments {
			warn("%s: %d comments reported, %d read", it.ID, it.ReportedComments, len(it.Comments))
		}
	}
	if more > 0 {
		out = append(out, fmt.Sprintf("%d more records look incomplete", more))
	}
	return out
}

// Fresh reports whether a snapshot read at readAt is still current for a view that polls every
// poll: older than two polls it is stale. A zero readAt is never fresh.
func Fresh(readAt, now time.Time, poll time.Duration) bool {
	return !readAt.IsZero() && now.Sub(readAt) <= 2*poll
}
