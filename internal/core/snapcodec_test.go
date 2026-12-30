package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fill sets every exported field under v to a value that is not its zero one and is unlike the others', so a field
// somebody adds to a snapshot and not to the codec comes back different.
func fill(v reflect.Value, n *int) {
	*n++
	switch v.Kind() {
	case reflect.String:
		v.SetString(fmt.Sprintf("s%d é\n\"<&>\x00", *n))
	case reflect.Int:
		v.SetInt(int64(*n * 1000003 * (1 - *n%2*2)))
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 3, 3))
		for i := range 3 {
			fill(v.Index(i), n)
		}
	case reflect.Struct:
		if v.Type() == reflect.TypeFor[time.Time]() {
			zones := []*time.Location{time.UTC, time.Local, time.FixedZone("", 5*3600+1800), time.FixedZone("", -7*3600)}
			v.Set(reflect.ValueOf(time.Date(1960+*n%100, 3, 4, 5, 6, 7, *n, zones[*n%4])))
			return
		}
		for i := range v.NumField() {
			fill(v.Field(i), n)
		}
	default:
		panic("the snapshot codec test knows no " + v.Kind().String())
	}
}

func filledSnapshot() TaskSnapshot {
	var s TaskSnapshot
	n := 0
	fill(reflect.ValueOf(&s).Elem(), &n)
	s.Slimmed = false // a whole snapshot; Slimmed ones have their own cases
	s.Issues = append(s.Issues, TaskIssue{}, TaskIssue{ID: "empty", Labels: []string{}, Deps: []TaskDep{}, Comments: []TaskComment{}},
		TaskIssue{ID: "blank", Description: " \n", CommentCount: 4, HasDescription: true})
	return s
}

func throughJSON(t *testing.T, s TaskSnapshot) TaskSnapshot {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var out TaskSnapshot
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// A kept snapshot comes back as the JSON files before it did, field for field: nil and empty slices apart, times to
// the nanosecond in the same zone. Read slim it is what Slim makes of that.
func TestSnapshotCodecKeepsEveryField(t *testing.T) {
	full := filledSnapshot()
	for name, s := range map[string]TaskSnapshot{"filled": full, "zero": {}, "no issues": {Tracker: "a", Issues: []TaskIssue{}, Warnings: []string{}}, "slimmed": full.Slim()} {
		disk := DiskSnapshotStore{Dir: t.TempDir()}
		disk.Save("/w/a", "fp", s)
		want := throughJSON(t, s)
		if got, ok := disk.Load("/w/a", "fp"); !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: ok %v\n got %+v\nwant %+v", name, ok, got, want)
		}
		slim, ok := SlimReads(disk).Load("/w/a", "fp")
		if want := want.Slim(); !ok || !reflect.DeepEqual(slim, want) {
			t.Errorf("%s, slim: ok %v\n got %+v\nwant %+v", name, ok, slim, want)
		}
	}
}

// The slices of the tasks are cut from one allocation: growing one must not write into the next.
func TestSnapshotCodecSlicesDoNotShareRoom(t *testing.T) {
	disk := DiskSnapshotStore{Dir: t.TempDir()}
	disk.Save("/w/a", "fp", filledSnapshot())
	got, _ := disk.Load("/w/a", "fp")
	want, _ := disk.Load("/w/a", "fp")
	a := &got.Issues[0]
	_, _, _ = append(a.Labels, "x"), append(a.Deps, TaskDep{DependsOn: "x"}), append(a.Comments, TaskComment{Text: "x"})
	if !reflect.DeepEqual(got, want) {
		t.Error("an append to one task's slice changed another task")
	}
}

// A file cut short, blanked or changed in any one byte is a miss: saves are not synced, so a power cut can leave one.
func TestDamagedSnapshotFileIsAMiss(t *testing.T) {
	disk := DiskSnapshotStore{Dir: t.TempDir()}
	disk.Save("/w/a", "fp", filledSnapshot())
	p := disk.path("/w/a")
	whole, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	check := func(what string, b []byte) {
		t.Helper()
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, ok := disk.Load("/w/a", "fp"); ok {
			t.Fatalf("%s: loaded", what)
		}
		if _, ok := LastGood(nil, disk); ok {
			t.Fatalf("%s: painted", what)
		}
	}
	for i := range whole {
		check(fmt.Sprintf("cut to %d", i), whole[:i])
		b := bytes.Clone(whole)
		b[i] ^= 0x10
		check(fmt.Sprintf("byte %d", i), b)
	}
	check("longer", append(bytes.Clone(whole), 0))
	check("blank", make([]byte, len(whole)))
	if err := os.WriteFile(p, whole, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := disk.Load("/w/a", "fp"); !ok {
		t.Error("the whole file is a miss")
	}
}

// The files of the JSON schema are neither read nor kept for ever; nothing else in the folder is touched.
func TestFilesOfTheJSONSchemaAreIgnoredAndPruned(t *testing.T) {
	disk := DiskSnapshotStore{Dir: t.TempDir()}
	disk.Save("/w/a", "fp", filledSnapshot())
	disk.SaveDiscovery("k", ProjectDiscovery{})
	old := strings.TrimSuffix(disk.path("/w/a"), snapExt) + ".json"
	if err := os.WriteFile(old, []byte(`{"v":2,"dir":"/w/a","fp":"fp","snapshot":{"Issues":[{"ID":"old"}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, ok := LastGood(nil, disk); !ok || strings.Contains(got.Issues[0].ID, "old") || len(got.Issues) != len(filledSnapshot().Issues) {
		t.Errorf("ok %v, %d issues", ok, len(got.Issues))
	}
	disk.Prune([]string{"/w/a"})
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("the old file is still there: %v", err)
	}
	for _, p := range []string{disk.path("/w/a"), filepath.Join(disk.Dir, "discovery.json")} {
		if _, err := os.Stat(p); err != nil {
			t.Error(err)
		}
	}
}

// What a load allocates does not grow with the number of tasks, which is what made reading a big cache slow.
func TestSnapshotLoadAllocationsDoNotGrowWithTheTasks(t *testing.T) {
	disk := DiskSnapshotStore{Dir: t.TempDir()}
	s := TaskSnapshot{Issues: make([]TaskIssue, 5000)}
	for i := range s.Issues {
		s.Issues[i] = TaskIssue{ID: fmt.Sprint("t-", i), Title: "a title", Description: "text", Labels: []string{"a", "b"}, Deps: []TaskDep{{DependsOn: "t-1", Type: "blocks"}},
			Comments: []TaskComment{{Author: "a", Text: "b"}}, CreatedAt: time.Unix(int64(i), 5).UTC()}
	}
	disk.Save("/w/a", "fp", s)
	if n := testing.AllocsPerRun(3, func() {
		if _, ok := disk.Load("/w/a", "fp"); !ok {
			t.Fatal("a miss")
		}
	}); n > 60 {
		t.Errorf("%v allocations for 5000 tasks", n)
	}
}

// FuzzDecodeSnapshot feeds the decoder sections whose checksums would be right. It must not panic, and what it accepts
// must survive being kept again.
func FuzzDecodeSnapshot(f *testing.F) {
	for _, s := range []TaskSnapshot{{}, filledSnapshot(), filledSnapshot().Slim()} {
		b := encodeSnapshot("/w/a", "fp", s)
		body := b[len(snapHeader("/w/a", "fp")):]
		n := int(body[0]) | int(body[1])<<8 | int(body[2])<<16
		f.Add(string(body[snapFrameSize:snapFrameSize+n]), string(body[snapFrameSize+n:]))
	}
	f.Add("\xff\xff\xff\xff\xff\xff\xff\xff\xff\x01", "\xff\xff\xff\xff\x0f")
	f.Fuzz(func(t *testing.T, list, text string) {
		_, _ = decodeSnapshot(list, "", true)
		s, err := decodeSnapshot(list, text, false)
		if err != nil {
			return
		}
		b := encodeSnapshot("/w/a", "fp", s)
		h := snapHeader("/w/a", "fp")
		again, err := readSnapshotBody(bytes.NewReader(b[len(h):]), h, int64(len(b)-len(h)), false)
		if err != nil || !reflect.DeepEqual(again, s) {
			t.Fatalf("err %v\n got %+v\nwant %+v", err, again, s)
		}
	})
}
