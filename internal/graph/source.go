package graph

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// IssueSource supplies the tracker's issues, dependencies included. Reading is its only job:
// it never writes and never runs a tool.
type IssueSource interface {
	Issues(ctx context.Context) ([]Issue, error)
}

// maxExport bounds how much of an export is read, so a runaway file cannot exhaust memory. The
// whole export is decoded into memory, so the working set is a small multiple of this (see
// docs/tool-contract.md, "Memory ceiling").
const maxExport = 64 << 20

// errTooLarge is what an export over maxExport reports, instead of a parse error on the
// truncated tail.
var errTooLarge = errors.New("export larger than 64 MiB: it is too large to analyze")

// capReader reads at most maxExport bytes and then fails with errTooLarge, so the reader can
// tell a too-large export from a malformed one.
type capReader struct {
	r io.Reader
	n int64
}

func (c *capReader) Read(p []byte) (int, error) {
	if c.n >= maxExport+1 {
		return 0, errTooLarge
	}
	if int64(len(p)) > maxExport+1-c.n {
		p = p[:maxExport+1-c.n]
	}
	n, err := c.r.Read(p)
	c.n += int64(n)
	if c.n > maxExport {
		return n - int(c.n-maxExport), errTooLarge
	}
	return n, err
}

func tooLarge(err error) bool {
	return errors.Is(err, errTooLarge) || errors.Is(err, bufio.ErrTooLong)
}

// rawIssue is the JSON shape the tracker writes, for the fields graph analysis reads: the one
// line of `.beads/issues.jsonl`, or one element of a `--json` array. Anything else in the
// record is ignored. Each dependency is the tracker's `{issue_id, depends_on_id, type}`; the
// `show --json` spellings `id` and `dependency_type` are accepted too.
type rawIssue struct {
	Kind         string          `json:"_type"` // bd export tags each record; only "issue" (or no tag) is an issue
	ID           string          `json:"id"`
	Title        string          `json:"title"`
	Status       string          `json:"status"`
	Priority     *int            `json:"priority"` // nil: the record carries none
	IssueType    string          `json:"issue_type"`
	UpdatedAt    string          `json:"updated_at"`
	Dependencies []rawDependency `json:"dependencies"`
	Blocks       []string        `json:"blocks"`
	Labels       []string        `json:"labels"`
}

type rawDependency struct {
	DependsOnID    string `json:"depends_on_id"`
	ID             string `json:"id"`
	Type           string `json:"type"`
	DependencyType string `json:"dependency_type"`

	Metadata json.RawMessage `json:"metadata"`
}

// UnmarshalJSON lets a dependency be a bare issue id (treated as a blocking one) as well as an
// object. Dispatching on the first non-whitespace byte avoids a failed string unmarshal on every
// object dependency (the common export shape).
func (d *rawDependency) UnmarshalJSON(b []byte) error {
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	b = b[i:]
	if len(b) > 0 && b[0] == '"' {
		var id string
		if err := json.Unmarshal(b, &id); err != nil {
			return err
		}
		*d = rawDependency{DependsOnID: id}
		return nil
	}
	*d = rawDependency{}
	type plain rawDependency
	return json.Unmarshal(b, (*plain)(d))
}

// defaultPriority is bd's default, used for a record that carries none (the task list reads it the same way).
const defaultPriority = 2

func (r rawIssue) issue() Issue {
	i := Issue{ID: r.ID, Title: r.Title, Status: ParseStatus(r.Status), Priority: defaultPriority, Type: r.IssueType, Blocks: r.Blocks, Labels: r.Labels}
	if r.Priority != nil {
		i.Priority = *r.Priority
	}
	// A missing or unparseable time is left zero: it only affects a staleness hint.
	if r.UpdatedAt != "" {
		if t, err := time.Parse(time.RFC3339, r.UpdatedAt); err == nil {
			i.UpdatedAt = t
		}
	}
	if len(r.Dependencies) > 0 {
		i.DependsOn = make([]Dependency, 0, len(r.Dependencies))
		for _, d := range r.Dependencies {
			target := d.DependsOnID
			if target == "" {
				target = d.ID
			}
			if target == "" {
				continue
			}
			t := d.Type
			if t == "" {
				t = d.DependencyType
			}
			// The owner of the record is the dependent, whatever issue_id says: a record that names
			// another issue_id would otherwise invert or lose the edge.
			dep := Dependency{ID: target, Type: ParseDepType(t)}
			if dep.Type == DepWaitsFor {
				dep.Gate = core.GateOf(d.Metadata)
			}
			i.DependsOn = append(i.DependsOn, dep)
		}
		if len(i.DependsOn) == 0 {
			i.DependsOn = nil
		}
	}
	return i
}

// defaultParseBufSize sizes initial read/scan buffers cleanly without allocating 2 MiB for small
// exports; bufio.Scanner still grows up to maxExport when a single line exceeds this.
const (
	minParseBufSize     = 4 << 10
	defaultParseBufSize = 64 << 10
)

func appendIssue(out []Issue, idx map[string]int, ri *rawIssue) []Issue {
	if ri.ID == "" || (ri.Kind != "" && ri.Kind != "issue") {
		return out
	}
	i := ri.issue()
	if at, dup := idx[i.ID]; dup {
		out[at] = i
		return out
	}
	idx[i.ID] = len(out)
	return append(out, i)
}

func decodeIssueArray(r io.Reader) ([]Issue, error) {
	var raws []rawIssue
	dec := json.NewDecoder(r)
	err := dec.Decode(&raws)
	if err == nil {
		if _, end := dec.Token(); tooLarge(end) {
			err = end
		} else if end != io.EOF {
			err = errors.New("unexpected data after the list")
		}
	}
	if tooLarge(err) {
		return nil, errTooLarge
	}
	if err != nil {
		return nil, fmt.Errorf("unreadable issue list: %w", err)
	}
	if len(raws) == 0 {
		return nil, nil
	}
	idx := make(map[string]int, len(raws))
	out := make([]Issue, 0, len(raws))
	for k := range raws {
		out = appendIssue(out, idx, &raws[k])
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// ParseIssues reads a JSON array of issues or JSONL (one issue per line, blank lines skipped).
// Records without an id are skipped; a repeated id keeps the last record in the first one's
// position, as the tracker's own loader does. Malformed JSON is an error, never a partial graph.
func ParseIssues(r io.Reader) ([]Issue, error) {
	return parseIssues(r, defaultParseBufSize)
}

func parseIssues(r io.Reader, bufSize int) ([]Issue, error) {
	if bufSize < minParseBufSize {
		bufSize = minParseBufSize
	} else if bufSize > defaultParseBufSize {
		bufSize = defaultParseBufSize
	}
	br := bufio.NewReaderSize(&capReader{r: r}, bufSize)
	first, err := peekNonSpace(br)
	switch {
	case err == io.EOF:
		return nil, nil
	case tooLarge(err):
		return nil, errTooLarge
	case err != nil:
		return nil, err
	case first == '[':
		return decodeIssueArray(br)
	default:
		sc := bufio.NewScanner(br)
		sc.Buffer(make([]byte, 0, bufSize), maxExport)
		idx := make(map[string]int)
		var out []Issue
		for n := 1; sc.Scan(); n++ {
			line := bytes.TrimSpace(sc.Bytes())
			if len(line) == 0 {
				continue
			}
			var ri rawIssue
			if err := json.Unmarshal(line, &ri); err != nil {
				if tooLarge(sc.Err()) { // the line is the truncated tail of an oversized export
					return nil, errTooLarge
				}
				return nil, fmt.Errorf("unreadable issue on line %d", n)
			}
			out = appendIssue(out, idx, &ri)
		}
		if err := sc.Err(); err != nil {
			if tooLarge(err) {
				return nil, errTooLarge
			}
			return nil, fmt.Errorf("unreadable issue export: %w", err)
		}
		return out, nil
	}
}

// parseIssueBytes parses an in-memory export slice (already checked against maxExport) without
// allocating intermediate bufio reader/scanner buffers.
func parseIssueBytes(b []byte) ([]Issue, error) {
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 {
		return nil, nil
	}
	if trimmed[0] == '[' {
		return decodeIssueArray(bytes.NewReader(trimmed))
	}
	idx := make(map[string]int)
	var out []Issue
	rem := b
	for n := 1; len(rem) > 0; n++ {
		var line []byte
		if nl := bytes.IndexByte(rem, '\n'); nl >= 0 {
			line = rem[:nl]
			rem = rem[nl+1:]
		} else {
			line = rem
			rem = nil
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var ri rawIssue
		if err := json.Unmarshal(line, &ri); err != nil {
			return nil, fmt.Errorf("unreadable issue on line %d", n)
		}
		out = appendIssue(out, idx, &ri)
	}
	return out, nil
}

func peekNonSpace(br *bufio.Reader) (byte, error) {
	for {
		b, err := br.ReadByte()
		if err != nil {
			return 0, err
		}
		switch b {
		case ' ', '\t', '\r', '\n':
			continue
		}
		return b, br.UnreadByte()
	}
}

// StaticSource serves a fixed issue list (tests and demos).
type StaticSource []Issue

func (s StaticSource) Issues(context.Context) ([]Issue, error) { return []Issue(s), nil }

// FileSource reads the tracker's JSONL export (.beads/issues.jsonl) from the tracker directory
// shared with the other modules, or from the working directory when none is set. It only reads
// a file: no tool runs.
//
// With a tracker directory set (Ref with a directory) the export must be in that directory:
// nothing above it is read, since an export in a parent belongs to another project. Without one
// (Dir, or a Ref with no directory) the lookup starts at the directory (or the working
// directory) and walks up through each parent, as the tracker itself does. In both cases an
// export (or .beads directory) that is a symlink resolving outside the directory it was found
// in is refused, so a planted link cannot point abacus at another project's file.
//
// The export is written by the tracker, and bd's default setup does not write one. When there is
// no export file, Fallback (when set) reads the tracker itself, read-only, as the same JSONL (the
// app passes bd's `export`); without one the missing export is reported plainly and Tasks shows
// the insights as unavailable. A stale export file is still read and flagged: Freshness reports
// how far behind the tracker's own data it is.
type FileSource struct {
	Ref *core.TrackerRef // when set, the tracker directory; "" means the working directory
	Dir string           // used when Ref is nil
	// Fallback reads the tracker as JSONL when no export file exists. It is never called when a
	// file is found, and never writes.
	Fallback func(context.Context) ([]byte, error)
}

// ExportFile is the tracker export FileSource reads, relative to a directory holding .beads.
var ExportFile = filepath.Join(".beads", "issues.jsonl")

func (s FileSource) dir() string {
	if s.Ref != nil {
		return s.Ref.Dir()
	}
	return s.Dir
}

// bounded reports whether the lookup stays in the tracker directory: a tracker directory is set.
func (s FileSource) bounded() bool { return s.Ref != nil && s.Ref.Dir() != "" }

var errOutside = errors.New("the issue export resolves outside the tracker directory (a symlink), so it was not read")

// locateStat finds the export along with its FileInfo so Freshness avoids a second os.Stat.
func (s FileSource) locateStat() (string, os.FileInfo, error) {
	dir := s.dir()
	if dir == "" {
		var err error
		if dir, err = os.Getwd(); err != nil {
			return "", nil, nil
		}
	}
	dir, _ = filepath.Abs(dir)
	for {
		p := filepath.Join(dir, ExportFile)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			if !within(dir, p) {
				return "", nil, errOutside
			}
			return p, fi, nil
		}
		parent := filepath.Dir(dir)
		if s.bounded() || parent == dir {
			return "", nil, nil
		}
		dir = parent
	}
}

// locate finds the export. It returns "" and a nil error when there is none, and an error when
// one was found but refused.
func (s FileSource) locate() (string, error) {
	p, _, err := s.locateStat()
	return p, err
}

// within reports whether file, with every symlink resolved, is inside root, also resolved.
func within(root, file string) bool {
	r, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	f, err := filepath.EvalSymlinks(file)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(r, f)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// Path is the export file this source would read, or "" when there is none (or it is refused).
func (s FileSource) Path() string {
	p, err := s.locate()
	if err != nil {
		return ""
	}
	return p
}

var errNoExport = errors.New("no " + filepath.ToSlash(ExportFile) + " export in this tracker, so there is nothing to analyze")

func (s FileSource) Issues(ctx context.Context) ([]Issue, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p, err := s.locate()
	if err != nil {
		return nil, err
	}
	if p == "" {
		if s.Fallback == nil {
			return nil, errNoExport
		}
		out, err := s.Fallback(ctx)
		if errors.Is(err, core.ErrOutputTooLarge) || len(out) > maxExport {
			return nil, errTooLarge
		}
		if err != nil {
			return nil, err
		}
		return parseIssueBytes(out)
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, fmt.Errorf("could not read the issue export: %w", err)
	}
	defer f.Close()
	bufSize := defaultParseBufSize
	if fi, err := f.Stat(); err == nil {
		if fi.Size() > maxExport {
			return nil, errTooLarge
		}
		if fi.Size() == 0 {
			return nil, nil
		}
		if fi.Size()+1 < int64(bufSize) {
			bufSize = int(fi.Size()) + 1
		}
	}
	return parseIssues(f, bufSize)
}

// staleSlack is how far the tracker data may be ahead of the export before the export counts
// as stale: the tracker writes the export moments after the data changes.
const staleSlack = 5 * time.Second

// Freshness compares the export's modification time with the tracker's own data in the same
// .beads directory.
type Freshness struct {
	Export time.Time
	// Data is the newest modification time among the tracker's database (.beads/*.db and its
	// write-ahead log) and Dolt directory; zero when the tracker keeps neither here.
	Data time.Time
}

// Behind is how far the export trails the data (zero when it does not).
func (f Freshness) Behind() time.Duration {
	if f.Data.IsZero() || !f.Data.After(f.Export) {
		return 0
	}
	return f.Data.Sub(f.Export)
}

// Stale reports an export that is older than the tracker data by more than staleSlack.
func (f Freshness) Stale() bool { return f.Behind() > staleSlack }

// FreshnessSource is an IssueSource that can say how current its export is.
type FreshnessSource interface {
	Freshness() (Freshness, bool)
}

// Freshness stats the export and the tracker data beside it. It reports false when there is no
// export to judge.
func (s FileSource) Freshness() (Freshness, bool) {
	p, fi, err := s.locateStat()
	if err != nil || p == "" || fi == nil {
		return Freshness{}, false
	}
	return Freshness{Export: fi.ModTime(), Data: newestData(filepath.Dir(p))}, true
}

// maxWalk bounds how many Dolt directory entries are looked at.
const maxWalk = 20000

// newestData is the newest modification time of the database files and Dolt directory in a
// .beads directory. Nothing is followed through a symlink.
func newestData(beads string) time.Time {
	var newest time.Time
	note := func(fi os.FileInfo) {
		if fi.ModTime().After(newest) {
			newest = fi.ModTime()
		}
	}
	if entries, err := os.ReadDir(beads); err == nil {
		for _, d := range entries {
			name := d.Name()
			if !strings.HasSuffix(name, ".db") && !strings.HasSuffix(name, ".db-wal") {
				continue
			}
			if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() {
				note(fi)
			}
		}
	}
	seen := 0
	_ = filepath.WalkDir(filepath.Join(beads, "dolt"), func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if seen++; seen > maxWalk {
			return filepath.SkipAll
		}
		if d.Type()&fs.ModeSymlink == 0 {
			if fi, err := d.Info(); err == nil {
				note(fi)
			}
		}
		return nil
	})
	return newest
}
