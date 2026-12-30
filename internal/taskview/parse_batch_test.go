package taskview

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"
)

// parseOneByOne is the reference: one line at a time, no goroutines.
func parseOneByOne(t *testing.T, in string) (ids []string, err error) {
	t.Helper()
	seen := map[string]int{}
	for n, line := range strings.Split(in, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var raw rawIssue
		if jerr := json.Unmarshal([]byte(line), &raw); jerr != nil {
			return nil, fmt.Errorf("%w (line %d)", ErrUnreadable, n+1)
		}
		if raw.Type != "" && raw.Type != "issue" {
			continue
		}
		iss, _, ierr := issueOf(raw)
		if ierr != nil {
			return nil, fmt.Errorf("%w (line %d: %v)", ErrUnreadable, n+1, ierr)
		}
		if at, dup := seen[iss.ID]; dup {
			ids[at] = iss.ID + "'"
		} else {
			seen[iss.ID] = len(ids)
			ids = append(ids, iss.ID)
		}
	}
	return ids, nil
}

func TestParseBatchesAgreeWithOneByOne(t *testing.T) {
	line := func(i int) string {
		return fmt.Sprintf(`{"id":"t-%d","title":"Task %d","status":"open","priority":%d}`, i, i, i%5)
	}
	build := func(n int, mutate func(i int, l string) string) string {
		var b strings.Builder
		for i := range n {
			b.WriteString(mutate(i, line(i)) + "\n")
		}
		return b.String()
	}
	same := func(_ int, l string) string { return l }
	cases := map[string]string{
		"empty":        "",
		"small":        build(3, same),
		"one batch":    build(batchLines, same),
		"many batches": build(batchLines*7+5, same),
		"no final nl":  strings.TrimSuffix(build(batchLines*3+1, same), "\n"),
		"blank lines":  build(500, func(i int, l string) string { return l + "\n  " }),
		"other types": build(500, func(i int, l string) string {
			return strings.Replace(l, `{"id"`, `{"_type":"memory","id"`, boolInt(i%3 == 0))
		}),
		"dups across": build(batchLines*4, func(i int, l string) string {
			return strings.Replace(l, fmt.Sprintf("t-%d\"", i), fmt.Sprintf("t-%d\"", i%(batchLines+3)), 1)
		}),
		"bad json mid": build(batchLines*5, func(i int, l string) string { return map[bool]string{true: "{nope", false: l}[i == batchLines*2+9] }),
		"bad id late": build(batchLines*5, func(i int, l string) string {
			return map[bool]string{true: `{"title":"x"}`, false: l}[i == batchLines*5-1]
		}),
		"two bad lines": build(batchLines*5, func(i int, l string) string { return map[bool]string{true: "{", false: l}[i == 70 || i == 300] }),
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			wantIDs, wantErr := parseOneByOne(t, in)
			snap, err := Parse(strings.NewReader(in), time.Time{}, "w")
			if (err == nil) != (wantErr == nil) || (err != nil && err.Error() != wantErr.Error()) {
				t.Fatalf("err = %v, want %v", err, wantErr)
			}
			if err != nil {
				return
			}
			got := make([]string, len(snap.Issues))
			for i, it := range snap.Issues {
				got[i] = it.ID
			}
			if len(wantIDs) == 0 {
				wantIDs = []string{}
			}
			if len(got) == 0 {
				got = []string{}
			}
			for i := range wantIDs { // the reference marks replaced records with a prime
				wantIDs[i] = strings.TrimSuffix(wantIDs[i], "'")
			}
			if !reflect.DeepEqual(got, wantIDs) {
				t.Fatalf("ids differ: got %d, want %d", len(got), len(wantIDs))
			}
		})
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// A read that fails after good records reports the read error, whatever batch it lands in.
func TestParseReadErrorAfterManyBatches(t *testing.T) {
	boom := errors.New("boom")
	in := strings.Repeat(`{"id":"a","title":"x"}`+"\n", batchLines*3)
	r := iotest.ErrReader(boom)
	_, err := Parse(io.MultiReader(strings.NewReader(in), r), time.Time{}, "w")
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
}

// Parse does not read from r after it has returned, even when an early bad record ends the read.
func TestParseStopsReadingBeforeItReturns(t *testing.T) {
	r := &afterReturnReader{r: strings.NewReader("{nope\n" + strings.Repeat(`{"id":"a","title":"x"}`+"\n", batchLines*200))}
	if _, err := Parse(r, time.Time{}, "w"); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("err = %v, want ErrUnreadable", err)
	}
	r.returned.Store(true)
	time.Sleep(10 * time.Millisecond)
	if r.late.Load() {
		t.Fatal("read after Parse returned")
	}
}

type afterReturnReader struct {
	r              io.Reader
	returned, late atomic.Bool
}

func (c *afterReturnReader) Read(p []byte) (int, error) {
	if c.returned.Load() {
		c.late.Store(true)
	}
	return c.r.Read(p)
}
