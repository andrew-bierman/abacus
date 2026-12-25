package taskview

import (
	"bytes"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/andrew-bierman/abacus/internal/core"
)

func parsed(t *testing.T, raw []byte) core.TaskSnapshot {
	t.Helper()
	s, err := Parse(bytes.NewReader(raw), fixedNow, "w")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Every record of an export is kept in order, whatever their number, and a later record of an id takes the place of
// the first wherever that was.
func TestParseKeepsEveryRecordInOrder(t *testing.T) {
	for _, n := range []int{0, 1, issuePage - 1, issuePage, issuePage + 1, 2*issuePage + 1} {
		raw := scaleExport(n)
		if n > 0 {
			raw = append(raw, `{"id":"w00-00000","title":"Again","status":"closed"}`...) // no newline at the end
		}
		s := parsed(t, raw)
		if len(s.Issues) != n {
			t.Fatalf("%d records: %d read", n, len(s.Issues))
		}
		for i, it := range s.Issues {
			want := fmt.Sprintf("Task %d: wire the thing", i)
			if i == 0 {
				want = "Again"
			}
			if it.Title != want {
				t.Fatalf("%d records: issue %d is %q", n, i, it.Title)
			}
		}
	}
}

// Nothing of one record is left in the next.
func TestParseCarriesNothingFromOneRecordToTheNext(t *testing.T) {
	s := parsed(t, []byte(`{"id":"a-1","title":"T","description":"D","priority":0,"labels":["x","y"],"dependencies":[{"depends_on_id":"a-9","type":"blocks"}],"comments":[{"author":"m","text":"c"}],"dependency_count":1,"comment_count":1}
{"id":"a-2","labels":["z"],"dependencies":[{"depends_on_id":"a-1"}],"comments":[{"text":"d"}]}
{"id":"a-3"}`))
	first, second, third := s.Issues[0], s.Issues[1], s.Issues[2]
	if !slices.Equal(first.Labels, []string{"x", "y"}) || first.Deps[0] != (core.TaskDep{DependsOn: "a-9", Type: "blocks"}) || first.Comments[0].Text != "c" {
		t.Errorf("first: %+v", first)
	}
	if second.Title != "" || second.Priority != defaultPriority || second.Deps[0].Type != "" || second.Comments[0].Author != "" || second.HasReportedDeps {
		t.Errorf("second: %+v", second)
	}
	if IssueHash(third) != IssueHash(core.TaskIssue{ID: "a-3", Priority: defaultPriority}) {
		t.Errorf("third: %+v", third)
	}
}

// A huge export cut inside its last record, or with one bad line, is refused and names the line; it is never a short list.
func TestParseRefusesADamagedLargeExport(t *testing.T) {
	raw := scaleExport(5000)
	bad := bytes.Replace(raw, []byte(`{"id":"w40-04000"`), []byte(`{"id":w40-04000"`), 1)
	for want, in := range map[string][]byte{"line 5000": raw[:len(raw)-20], "line 4001": bad} {
		s, err := Parse(bytes.NewReader(in), time.Time{}, "w")
		if !errors.Is(err, ErrUnreadable) || !strings.Contains(err.Error(), want) || len(s.Issues) != 0 {
			t.Errorf("%d issues, %v, want %s", len(s.Issues), err, want)
		}
	}
}

// Collecting the issues costs them once in pages and once joined, not a copy of the list each time it grows (five
// times over). The list is measured alone: under -race the decoder's own buffers are not reused reliably.
func TestTheIssueListIsNotRecopiedAsItGrows(t *testing.T) {
	const n = 20000
	var was, is runtime.MemStats
	runtime.ReadMemStats(&was)
	var l issueList
	for i := range n {
		l.add(core.TaskIssue{Priority: i})
	}
	all := l.join()
	runtime.ReadMemStats(&is)
	if len(all) != n || all[n-1].Priority != n-1 {
		t.Fatalf("%d issues, the last %d", len(all), all[len(all)-1].Priority)
	}
	if got, limit := is.TotalAlloc-was.TotalAlloc, uint64(n)*uint64(unsafe.Sizeof(core.TaskIssue{}))*5/2; got > limit {
		t.Errorf("collecting %d issues allocated %d bytes, want at most %d", n, got, limit)
	}
}

// A refresh that found one change does not serialize the thousands of tasks that are the same.
func TestDiffOfARefreshHashesOnlyWhatDiffers(t *testing.T) {
	raw := scaleExport(5000)
	old, cur := parsed(t, raw), parsed(t, raw)
	cur.Issues[7].Title = "Renamed"
	old.Issues[9].Labels, cur.Issues[9].Labels = []string{"b", "a"}, []string{"a", "b"} // the same labels in another order
	var d Change
	allocs := testing.AllocsPerRun(1, func() { d = Diff(old, cur) })
	if !slices.Equal(d.Changed, []string{cur.Issues[7].ID}) || len(d.Added)+len(d.Removed) != 0 || d.Newest != cur.Issues[7].ID {
		t.Errorf("%+v", d)
	}
	if allocs > 5000 {
		t.Errorf("%v allocations to find one change in 5,000 tasks", allocs)
	}
}

// An epic with many blockers holds its children while one of them is open, and none when all are closed.
func TestAWideEpicHoldsItsChildren(t *testing.T) {
	s := wideEpic(200)
	if v := Build(s, s.ReadAt); v.Ready() != 201 {
		t.Fatalf("all blockers closed: %d ready, want 201", v.Ready())
	}
	s.Issues[0].Status = "open"
	v := Build(s, s.ReadAt)
	if r, _ := v.Row("kid-00007"); r.HeldBy != "epic" || !r.Blocked || v.Ready() != 1 {
		t.Errorf("one blocker open: %+v, %d ready", r, v.Ready())
	}
	if r, _ := v.Row("epic"); r.BlockedBy != 1 {
		t.Errorf("the epic is blocked by %d", r.BlockedBy)
	}
}

// Text sorts without regard to case, numbers by value, an empty title last either way; an id twice stays as it came.
func TestTitleSortIsTotal(t *testing.T) {
	s := core.TaskSnapshot{ReadAt: fixedNow}
	for i, title := range []string{"task 10", "", "Task 2", "alpha", "ALPHA", "Same", "Same"} {
		s.Issues = append(s.Issues, core.TaskIssue{ID: fmt.Sprintf("a-%d", min(i, 5)), Title: title, Status: "open", Priority: i})
	}
	for desc, want := range map[bool]string{false: "4 3 5 6 2 0 1", true: "0 2 5 6 3 4 1"} {
		var got []string
		for _, r := range Build(s, fixedNow).List(ListOptions{Preset: PresetAll, Sort: Sort{SortTitle, desc}}).Rows {
			got = append(got, fmt.Sprint(r.Priority))
		}
		if g := strings.Join(got, " "); g != want {
			t.Errorf("descending %v: %s, want %s", desc, g, want)
		}
	}
}
