package core

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"strings"
	"time"
)

// The file of one kept snapshot (DiskSnapshotStore). Decoding these is most of what a warm `abacus workspaces` and
// the first paint of `serve` do, so the tasks are not JSON:
//
//	{"v":3,"dir":"/w/a","fp":"..."}\n   the header line, compared as bytes, so a miss costs only this much
//	frame                               the length and checksum of each section (the list's covers the header line too)
//	list section                        everything a list, tree or board shows
//	text section                        descriptions, designs, notes, acceptance and comments
//
// Each section becomes one string that the fields are cut from, so a load allocates a handful of times whatever the
// number of tasks. The text is apart because it is most of the bytes and an all-projects list never shows it: a
// reader that keeps none (SlimReads) does not read it from disk, and one that drops it later (Slim) frees it.
//
// Changing what is written here, or a field of TaskSnapshot, needs a new snapFileVersion.

// snapHead is the header line.
type snapHead struct {
	V   int    `json:"v"`
	Dir string `json:"dir"`
	FP  string `json:"fp"`
}

// snapHeader is how the file of dir's snapshot read at fp begins, so a miss is told without reading its tasks.
func snapHeader(dir, fp string) []byte {
	b, err := json.Marshal(snapHead{snapFileVersion, dir, fp})
	if err != nil {
		return nil
	}
	return append(b, '\n')
}

// maxSnapHeader bounds the header line of a file whose folder is not known yet.
const maxSnapHeader = 64 << 10

// snapFrameSize is the two section lengths (8 bytes each) and their two checksums (4 bytes each).
const snapFrameSize = 24

var (
	crcTable       = crc32.MakeTable(crc32.Castagnoli)
	errSnapDamaged = errors.New("damaged snapshot file")
)

// encodeSnapshot is the whole file. It is nil when it would be larger than maxSnapFile.
func encodeSnapshot(dir, fp string, snap TaskSnapshot) []byte {
	head := snapHeader(dir, fp)
	if head == nil {
		return nil
	}
	size, textSize := 0, 16 // about: a buffer that has to grow is only slower
	for i := range snap.Issues {
		it := &snap.Issues[i]
		size += 160 + len(it.Title)
		textSize += 20 + len(it.Description) + len(it.Design) + len(it.Notes) + len(it.Acceptance)
		for j := range it.Comments {
			textSize += 32 + len(it.Comments[j].Text)
		}
	}
	var list, text snapWriter
	text.b = make([]byte, 0, textSize)
	list.b = make([]byte, 0, len(head)+snapFrameSize+size+textSize) // the sections end up behind each other in it
	list.b = append(list.b, head...)
	list.b = append(list.b, make([]byte, snapFrameSize)...)
	start := len(list.b)

	list.str(snap.Tracker)
	list.str(snap.Root)
	list.time(snap.ReadAt)
	list.bool(snap.DepsUnknown)
	list.bool(snap.Slimmed)
	list.strs(snap.Warnings)
	labels, deps, comments := 0, 0, 0
	for i := range snap.Issues {
		labels += len(snap.Issues[i].Labels)
		deps += len(snap.Issues[i].Deps)
		comments += len(snap.Issues[i].Comments)
	}
	list.count(len(snap.Issues), snap.Issues == nil)
	list.uint(uint64(labels))
	list.uint(uint64(deps))
	text.uint(uint64(comments))
	for i := range snap.Issues {
		list.issue(&snap.Issues[i])
		text.issueText(&snap.Issues[i])
	}
	listLen := len(list.b) - start
	b := append(list.b, text.b...)
	if len(b) > maxSnapFile {
		return nil
	}
	frame := b[len(head):start]
	binary.LittleEndian.PutUint64(frame[0:], uint64(listLen))
	binary.LittleEndian.PutUint64(frame[8:], uint64(len(text.b)))
	binary.LittleEndian.PutUint32(frame[16:], crc32.Update(crc32.Checksum(head, crcTable), crcTable, b[start:start+listLen]))
	binary.LittleEndian.PutUint32(frame[20:], crc32.Checksum(text.b, crcTable))
	return b
}

// readSnapshotBody reads what follows the header line head of a file, of which rest bytes are left. With slim it leaves
// the text unread and returns what Slim would have made of the whole.
func readSnapshotBody(r io.Reader, head []byte, rest int64, slim bool) (TaskSnapshot, error) {
	var frame [snapFrameSize]byte
	if _, err := io.ReadFull(r, frame[:]); err != nil {
		return TaskSnapshot{}, err
	}
	listLen, textLen := binary.LittleEndian.Uint64(frame[0:]), binary.LittleEndian.Uint64(frame[8:])
	if listLen > maxSnapFile || textLen > maxSnapFile || int64(snapFrameSize+listLen+textLen) != rest { // a file cut short, or with something after it
		return TaskSnapshot{}, errSnapDamaged
	}
	buf := make([]byte, min(64<<10, max(listLen, textLen)))
	list, err := readSection(r, int(listLen), crc32.Checksum(head, crcTable), binary.LittleEndian.Uint32(frame[16:]), buf)
	if err != nil {
		return TaskSnapshot{}, err
	}
	if slim {
		return decodeSnapshot(list, "", true)
	}
	text, err := readSection(r, int(textLen), 0, binary.LittleEndian.Uint32(frame[20:]), buf)
	if err != nil {
		return TaskSnapshot{}, err
	}
	return decodeSnapshot(list, text, false)
}

// readSection reads n bytes into one string. With what was summed before them (got) their checksum is sum.
func readSection(r io.Reader, n int, got, sum uint32, buf []byte) (string, error) {
	var b strings.Builder
	b.Grow(n)
	for n > 0 {
		part := buf[:min(n, len(buf))]
		if _, err := io.ReadFull(r, part); err != nil {
			return "", err
		}
		got = crc32.Update(got, crcTable, part)
		b.Write(part)
		n -= len(part)
	}
	if got != sum {
		return "", errSnapDamaged
	}
	return b.String(), nil
}

// readSnapHeader is the header line of a file whose folder is not known: what it says, and its bytes.
func readSnapHeader(r *bufio.Reader) (snapHead, []byte, error) {
	line, err := r.ReadSlice('\n')
	if err != nil { // also a line longer than r's buffer
		return snapHead{}, nil, err
	}
	var h snapHead
	if err := json.Unmarshal(line, &h); err != nil {
		return snapHead{}, nil, err
	}
	want := snapHeader(h.Dir, h.FP)
	if h.V != snapFileVersion || h.Dir == "" || !bytes.Equal(line, want) {
		return snapHead{}, nil, errSnapDamaged
	}
	return h, want, nil
}

// decodeSnapshot cuts a snapshot from its two sections. The checksums tell damage, not a file somebody made, so
// every length is still checked against what is left.
func decodeSnapshot(list, text string, slim bool) (TaskSnapshot, error) {
	l, t := snapReader{s: list}, snapReader{s: text}
	var snap TaskSnapshot
	snap.Tracker = l.str()
	snap.Root = l.str()
	snap.ReadAt = l.time()
	snap.DepsUnknown = l.bool()
	snap.Slimmed = l.bool()
	snap.Warnings = l.strs(new([]string))
	n, isNil := l.count(minIssueBytes)
	labels := make([]string, l.total(1))
	deps := make([]TaskDep, l.total(minDepBytes))
	var comments []TaskComment
	if !slim {
		comments = make([]TaskComment, t.total(minCommentBytes))
	}
	if l.bad || t.bad {
		return TaskSnapshot{}, errSnapDamaged
	}
	if !isNil || (slim && !snap.Slimmed) { // Slim makes a list of none out of no list
		snap.Issues = make([]TaskIssue, n)
	}
	for i := range snap.Issues {
		it := &snap.Issues[i]
		hasText, commentCount := l.issue(it, &labels, &deps)
		if slim && !snap.Slimmed {
			it.HasDescription, it.CommentCount = it.HasDescription || hasText, max(it.CommentCount, commentCount)
		}
		if !slim {
			t.issueText(it, &comments)
		}
		if l.bad || t.bad {
			return TaskSnapshot{}, errSnapDamaged
		}
	}
	if l.s != "" || t.s != "" {
		return TaskSnapshot{}, errSnapDamaged
	}
	snap.Slimmed = snap.Slimmed || slim
	return snap, nil
}

// snapWriter appends values: numbers as varints, a string as its length and bytes, a slice as its length plus one
// (0 is nil, which JSON output tells from empty).
type snapWriter struct{ b []byte }

func (w *snapWriter) uint(v uint64) { w.b = binary.AppendUvarint(w.b, v) }
func (w *snapWriter) int(v int)     { w.b = binary.AppendVarint(w.b, int64(v)) }
func (w *snapWriter) str(s string)  { w.uint(uint64(len(s))); w.b = append(w.b, s...) }

func (w *snapWriter) bool(v bool) {
	if v {
		w.b = append(w.b, 1)
	} else {
		w.b = append(w.b, 0)
	}
}

func (w *snapWriter) count(n int, isNil bool) {
	if isNil {
		w.uint(0)
	} else {
		w.uint(uint64(n) + 1)
	}
}

func (w *snapWriter) strs(v []string) {
	w.count(len(v), v == nil)
	for _, s := range v {
		w.str(s)
	}
}

// The first byte of a time.
const (
	timeZero   = iota
	timeUTC    // seconds and nanoseconds
	timeOffset // and the seconds east of UTC
)

func (w *snapWriter) time(t time.Time) {
	if t.IsZero() {
		w.b = append(w.b, timeZero)
		return
	}
	_, off := t.Zone()
	if off == 0 {
		w.b = append(w.b, timeUTC)
	} else {
		w.b = append(w.b, timeOffset)
	}
	w.b = binary.AppendVarint(w.b, t.Unix())
	w.uint(uint64(t.Nanosecond()))
	if off != 0 {
		w.int(off)
	}
}

// issue writes what a list needs of it, and what Slim keeps of its text.
func (w *snapWriter) issue(it *TaskIssue) {
	w.str(it.ID)
	w.str(it.Title)
	w.str(it.Status)
	w.int(it.Priority)
	w.str(it.Type)
	w.str(it.Assignee)
	w.strs(it.Labels)
	w.time(it.CreatedAt)
	w.time(it.UpdatedAt)
	w.time(it.ClosedAt)
	w.time(it.DeferUntil)
	w.str(it.CloseReason)
	w.count(len(it.Deps), it.Deps == nil)
	for _, d := range it.Deps {
		w.str(d.DependsOn)
		w.str(d.Type)
		w.str(d.Gate)
	}
	w.str(it.Workspace)
	w.int(it.ReportedDeps)
	w.int(it.ReportedComments)
	w.bool(it.HasReportedDeps)
	w.bool(it.HasDescription)
	w.int(it.CommentCount)
	w.bool(strings.TrimSpace(it.Description) != "")
	w.uint(uint64(len(it.Comments)))
}

func (w *snapWriter) issueText(it *TaskIssue) {
	w.str(it.Description)
	w.str(it.Design)
	w.str(it.Notes)
	w.str(it.Acceptance)
	w.count(len(it.Comments), it.Comments == nil)
	for _, c := range it.Comments {
		w.str(c.Author)
		w.str(c.Text)
		w.time(c.CreatedAt)
	}
}

// The fewest bytes one of these takes, so a made-up count cannot ask for much more memory than the file has bytes.
const (
	minIssueBytes   = 21
	minDepBytes     = 3
	minCommentBytes = 3
)

// snapReader cuts values off the front of s. After the first one that does not fit, bad is set and everything is zero.
type snapReader struct {
	s    string
	bad  bool
	zone *time.Location // the last fixed zone made, since a tracker's times mostly share one
	off  int
}

func (r *snapReader) fail() { r.bad, r.s = true, "" }

func (r *snapReader) uint() uint64 {
	var v uint64
	for i := 0; i < len(r.s) && i < binary.MaxVarintLen64; i++ {
		c := r.s[i]
		if c < 0x80 {
			if i == binary.MaxVarintLen64-1 && c > 1 {
				break
			}
			r.s = r.s[i+1:]
			return v | uint64(c)<<(7*i)
		}
		v |= uint64(c&0x7f) << (7 * i)
	}
	r.fail()
	return 0
}

func (r *snapReader) int64() int64 {
	u := r.uint()
	return int64(u>>1) ^ -int64(u&1)
}

func (r *snapReader) int() int { return int(r.int64()) }

func (r *snapReader) byte() byte {
	if r.s == "" {
		r.fail()
		return 0
	}
	c := r.s[0]
	r.s = r.s[1:]
	return c
}

func (r *snapReader) bool() bool { return r.byte() != 0 }

func (r *snapReader) str() string {
	n := r.uint()
	if n > uint64(len(r.s)) {
		r.fail()
		return ""
	}
	s := r.s[:n]
	r.s = r.s[n:]
	return s
}

// total is a number of things that take at least size bytes each.
func (r *snapReader) total(size int) int {
	n := r.uint()
	if n > uint64(len(r.s)/size) {
		r.fail()
		return 0
	}
	return int(n)
}

// count is the length of a slice whose elements take at least size bytes each.
func (r *snapReader) count(size int) (n int, isNil bool) {
	v := r.uint()
	if v == 0 {
		return 0, true
	}
	if v-1 > uint64(len(r.s)/size) {
		r.fail()
		return 0, true
	}
	return int(v - 1), false
}

// carve is the next n of slab, or a new slice when it does not hold that many. An append to one of them copies.
func carve[T any](slab *[]T, n int) []T {
	if n == 0 || n > len(*slab) { // an empty one is not nil, whatever the slab is
		return make([]T, n)
	}
	out := (*slab)[:n:n]
	*slab = (*slab)[n:]
	return out
}

func (r *snapReader) strs(slab *[]string) []string {
	n, isNil := r.count(1)
	if isNil {
		return nil
	}
	out := carve(slab, n)
	for i := range out {
		out[i] = r.str()
	}
	return out
}

// time is the time as decoding it from JSON would give it: in UTC, in the local zone when that has its offset, or
// in a zone of just the offset.
func (r *snapReader) time() time.Time {
	kind := r.byte()
	if kind == timeZero {
		return time.Time{}
	}
	sec, nsec := r.int64(), r.uint()
	if kind > timeOffset || nsec >= uint64(time.Second) {
		r.fail()
		return time.Time{}
	}
	t := time.Unix(sec, int64(nsec))
	if kind == timeUTC {
		return t.UTC()
	}
	off := r.int()
	if _, local := t.Zone(); local == off {
		return t
	}
	if r.zone == nil || r.off != off {
		r.zone, r.off = time.FixedZone("", off), off
	}
	return t.In(r.zone)
}

func (r *snapReader) issue(it *TaskIssue, labels *[]string, deps *[]TaskDep) (hasText bool, comments int) {
	it.ID = r.str()
	it.Title = r.str()
	it.Status = r.str()
	it.Priority = r.int()
	it.Type = r.str()
	it.Assignee = r.str()
	it.Labels = r.strs(labels)
	it.CreatedAt = r.time()
	it.UpdatedAt = r.time()
	it.ClosedAt = r.time()
	it.DeferUntil = r.time()
	it.CloseReason = r.str()
	if n, isNil := r.count(minDepBytes); !isNil {
		it.Deps = carve(deps, n)
		for i := range it.Deps {
			it.Deps[i] = TaskDep{DependsOn: r.str(), Type: r.str(), Gate: r.str()}
		}
	}
	it.Workspace = r.str()
	it.ReportedDeps = r.int()
	it.ReportedComments = r.int()
	it.HasReportedDeps = r.bool()
	it.HasDescription = r.bool()
	it.CommentCount = r.int()
	return r.bool(), int(r.uint())
}

func (r *snapReader) issueText(it *TaskIssue, comments *[]TaskComment) {
	it.Description = r.str()
	it.Design = r.str()
	it.Notes = r.str()
	it.Acceptance = r.str()
	if n, isNil := r.count(minCommentBytes); !isNil {
		it.Comments = carve(comments, n)
		for i := range it.Comments {
			it.Comments[i] = TaskComment{Author: r.str(), Text: r.str(), CreatedAt: r.time()}
		}
	}
}
