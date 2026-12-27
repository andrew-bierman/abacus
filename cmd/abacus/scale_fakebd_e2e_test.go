package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// The harness of the scale tests (scale_*_e2e_test.go): generated trackers, a stand-in `bd` that serves them and
// logs every call, and the built binary run over them as separate processes. The tests assert what a user sees
// (rows, counts, warnings) and how many trackers were read, never how long it took.
//
// The stand-in keeps what abacus relies on in the real bd 1.3.4: the embedded store's layout, a manifest that moves
// on every write and never on a read, one JSON issue per line from `export`, and exit 1 with a reason on stderr.
// TestScaleFakeMatchesRealBd holds it to the real one where that is installed.

// fakeScaleBd answers the two calls these tests may cause and refuses (and logs) any other. The manifest's root
// hash names the data file, so a write is one rename, as a commit is: no read sees new tasks under an old manifest.
// Files in the store folder steer it: "hold" makes an export hang while it exists, "fail" makes it fail.
const fakeScaleBd = `#!/bin/sh
log="${0%/*}/calls.log"
dir=$PWD
if [ "$1" = -C ]; then dir=$2; shift 2; fi
case "$*" in
"--readonly version --json")
  echo '{"branch":"HEAD","build":"fake","commit":"fake","schema_version":1,"version":"1.3.4"}'; exit 0 ;;
"--readonly export") ;;
*) printf 'refused\t%s\t%s\n' "$dir" "$*" >>"$log"
  echo "Error: unknown command \"$*\" for \"bd\"" >&2; exit 1 ;;
esac
printf 'export\t%s\n' "$dir" >>"$log"
store="$dir/.beads/embeddeddolt/fx"
n=0
while [ -e "$store/hold" ] && [ $n -lt 1200 ]; do sleep 0.1; n=$((n+1)); done
if [ -e "$store/fail" ]; then echo "Error: failed to open database: fixture store is broken" >&2; exit 1; fi
IFS=: read -r _ _ _ root _ <"$store/.dolt/noms/manifest" || [ -n "$root" ] || exit 1
cat "$store/data-$root.jsonl" || exit 1
printf 'served\t%s\n' "$dir" >>"$log"
`

// fxTask is one generated task.
type fxTask struct {
	ID, Title, Status string
	Priority          int
	BlockedBy         string
}

// line is t as bd exports it.
func (t fxTask) line() []byte {
	m := map[string]any{"_type": "issue", "id": t.ID, "title": t.Title, "status": t.Status, "priority": t.Priority, "issue_type": "task",
		"created_at": "2026-01-02T03:04:05Z", "updated_at": "2026-01-02T03:04:05Z", "dependency_count": 0, "dependent_count": 0, "comment_count": 0}
	if t.BlockedBy != "" {
		m["dependency_count"] = 1
		m["dependencies"] = []map[string]string{{"issue_id": t.ID, "depends_on_id": t.BlockedBy, "type": "blocks", "created_at": "2026-01-02T03:04:05Z", "created_by": "fixture-user", "metadata": "{}"}}
	}
	b, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	return append(b, '\n')
}

// fxTasks is n tasks, every fourth closed and every third open one blocked by the task before it.
func fxTasks(n int) []fxTask {
	out := make([]fxTask, n)
	for i := range out {
		out[i] = fxTask{ID: fmt.Sprintf("fx-%d", i+1), Title: fmt.Sprintf("fixture task %d", i+1), Status: "open", Priority: i % 5}
		switch {
		case i%4 == 3:
			out[i].Status = "closed"
		case i%3 == 2:
			out[i].BlockedBy = out[i-1].ID
		}
	}
	return out
}

// tracker is one generated tracker.
type tracker struct {
	t     *testing.T
	name  string
	dir   string
	tasks []fxTask
	rev   int
}

func (k *tracker) store() string { return filepath.Join(k.dir, ".beads", "embeddeddolt", "fx") }

// commit writes the tracker's tasks as bd would: the data first, then the manifest that names it, renamed into place.
func (k *tracker) commit() {
	k.t.Helper()
	k.rev++
	var b bytes.Buffer
	for _, t := range k.tasks {
		b.Write(t.line())
	}
	root := fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%s %d", k.dir, k.rev)))[:32]
	k.write(filepath.Join(k.store(), "data-"+root+".jsonl"), b.Bytes())
	noms, zero := filepath.Join(k.store(), ".dolt", "noms"), strings.Repeat("0", 32)
	k.write(filepath.Join(noms, "manifest.tmp"), []byte("5:__DOLT__:"+zero+":"+root+":"+zero+":"+strings.Repeat("v", 32)+":3116"))
	if err := os.Rename(filepath.Join(noms, "manifest.tmp"), filepath.Join(noms, "manifest")); err != nil {
		k.t.Fatal(err)
	}
}

func (k *tracker) write(path string, b []byte) {
	k.t.Helper()
	if err := os.WriteFile(path, b, 0o600); err != nil {
		k.t.Fatal(err)
	}
}

// set turns a control file ("hold", "fail") on or off.
func (k *tracker) set(control string, on bool) {
	k.t.Helper()
	p := filepath.Join(k.store(), control)
	if on {
		k.write(p, nil)
	} else if err := os.Remove(p); err != nil {
		k.t.Fatal(err)
	}
}

// fleet is a tree of generated trackers, the stand-in bd that serves them, and an isolated home.
type fleet struct {
	t        *testing.T
	bin, bd  string // abacus and the stand-in
	root     string
	home     string
	trackers []*tracker
}

// newFleet makes n trackers of perTracker tasks, in groups nested one to three folders deep. Skipped with -short.
func newFleet(t *testing.T, n, perTracker int) *fleet {
	t.Helper()
	if testing.Short() {
		t.Skip("-short")
	}
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in tool is a shell script")
	}
	base, err := filepath.EvalSymlinks(t.TempDir()) // the scan names folders by their real path
	if err != nil {
		t.Fatal(err)
	}
	f := &fleet{t: t, bin: builtAbacus(t), bd: filepath.Join(base, "tool", "bd"), root: filepath.Join(base, "tree"), home: filepath.Join(base, "home")}
	for _, d := range []string{filepath.Dir(f.bd), f.root, f.home} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(f.bd, []byte(fakeScaleBd), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range n {
		k := &tracker{t: t, name: fmt.Sprintf("proj-%03d", i), tasks: fxTasks(perTracker)}
		k.dir = filepath.Join(f.root, fmt.Sprintf("g%d", i%17), filepath.Join([]string{"a", "b"}[:i%3]...), k.name)
		if err := os.MkdirAll(filepath.Join(k.store(), ".dolt", "noms"), 0o755); err != nil {
			t.Fatal(err)
		}
		k.write(filepath.Join(k.dir, ".beads", "metadata.json"), []byte(`{"database":"dolt","backend":"dolt","dolt_mode":"embedded","dolt_database":"fx"}`))
		k.commit()
		f.trackers = append(f.trackers, k)
	}
	return f
}

// cmd is one abacus process over the fleet. It runs in "/", so no tracker above a working directory is ever found.
func (f *fleet) cmd(ctx context.Context, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, f.bin, args...)
	c.Dir = "/"
	c.Env = []string{"HOME=" + f.home, "XDG_STATE_HOME=" + f.home + "/s", "XDG_CONFIG_HOME=" + f.home + "/c", "XDG_DATA_HOME=" + f.home + "/d",
		"XDG_CACHE_HOME=" + f.home + "/x", "TMPDIR=" + os.TempDir(), "PATH=/usr/bin:/bin", "ABACUS_BD_BIN=" + f.bd, "ABACUS_ROOTS=" + f.root, "ABACUS_UPDATE_CHECK=0"}
	c.WaitDelay = 5 * time.Second
	return c
}

// scaleWait bounds every wait of these tests. It is only reached when something is broken.
const scaleWait = 100 * time.Second

// output runs abacus to its end and returns its standard output. Safe on any goroutine.
func (f *fleet) output(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), scaleWait)
	defer cancel()
	c := f.cmd(ctx, args...)
	var stderr bytes.Buffer
	c.Stderr = &stderr
	out, err := c.Output()
	if err != nil {
		return out, fmt.Errorf("abacus %s: %w\n%s", strings.Join(args, " "), err, &stderr)
	}
	return out, nil
}

// json runs abacus with --json and decodes what it prints into v.
func (f *fleet) json(v any, args ...string) {
	f.t.Helper()
	out, err := f.output(append(args, "--json")...)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := json.Unmarshal(out, v); err != nil {
		f.t.Fatalf("abacus %v: %v: %.300s", args, err, out)
	}
}

// calls is how often each tracker was asked for an export since the last call of forget, by folder. served counts
// the exports that ran to their end instead. A call the stand-in does not know fails the test.
func (f *fleet) calls(event string) map[string]int {
	f.t.Helper()
	b, err := os.ReadFile(f.log())
	if err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	out := map[string]int{}
	for l := range strings.Lines(string(b)) {
		kind, dir, _ := strings.Cut(strings.TrimSuffix(l, "\n"), "\t")
		if kind == "refused" {
			f.t.Fatalf("a bd call the stand-in does not serve: %s", dir)
		}
		if kind == event {
			out[dir]++
		}
	}
	return out
}

func (f *fleet) log() string { return filepath.Join(filepath.Dir(f.bd), "calls.log") }

// forget starts the count of tracker reads again. No abacus may be running.
func (f *fleet) forget() {
	f.t.Helper()
	if err := os.WriteFile(f.log(), nil, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

// wantReads fails unless exactly these trackers were read, once each, since forget; it then forgets them.
func (f *fleet) wantReads(when string, want ...*tracker) {
	f.t.Helper()
	got := f.calls("export")
	for _, k := range want {
		if got[k.dir] != 1 {
			f.t.Errorf("%s: %s was read %d times, want once", when, k.name, got[k.dir])
		}
		delete(got, k.dir)
	}
	if len(got) > 0 {
		f.t.Errorf("%s: %d trackers were read that should not have been: %.300v", when, len(got), got)
	}
	if f.t.Failed() {
		f.t.FailNow()
	}
	f.forget()
}

// row is the part of a listed task the tests compare.
type row struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Workspace string `json:"workspace"`
	Blocked   bool   `json:"blocked"`
}

type listing struct {
	Rows     []row    `json:"rows"`
	Matched  int      `json:"matched"`
	Total    int      `json:"total"`
	Warnings []string `json:"warnings"`
	Progress *struct {
		Done  int `json:"done"`
		Total int `json:"total"`
	} `json:"progress"`
}

// rowsOf is every task of ks as the all-workspaces list must show it, sorted.
func rowsOf(ks ...*tracker) []string {
	var out []string
	for _, k := range ks {
		status := map[string]string{}
		for _, t := range k.tasks {
			status[t.ID] = t.Status
		}
		for _, t := range k.tasks {
			blocked := t.Status != "closed" && t.BlockedBy != "" && status[t.BlockedBy] != "closed"
			out = append(out, row{k.name + ":" + t.ID, t.Title, t.Status, k.name, blocked}.key())
		}
	}
	slices.Sort(out)
	return out
}

func (r row) key() string {
	return fmt.Sprintf("%s|%s|%s|%s|blocked=%v", r.Workspace, r.ID, r.Title, r.Status, r.Blocked)
}

// sameRows is nil when l holds exactly the tasks of ks.
func (l listing) sameRows(ks ...*tracker) error {
	got, want := make([]string, len(l.Rows)), rowsOf(ks...)
	for i, r := range l.Rows {
		got[i] = r.key()
	}
	slices.Sort(got)
	if slices.Equal(got, want) {
		return nil
	}
	for i := range min(len(got), len(want)) {
		if got[i] != want[i] {
			return fmt.Errorf("%d rows, want %d; first difference: %q, want %q (warnings %.300v)", len(got), len(want), got[i], want[i], l.Warnings)
		}
	}
	return fmt.Errorf("%d rows, want %d (warnings %.300v)", len(got), len(want), l.Warnings)
}

// wantList lists every task of every workspace in a new process and fails unless they are those of ks.
func (f *fleet) wantList(when string, ks ...*tracker) listing {
	f.t.Helper()
	var l listing
	f.json(&l, "tasks", "list", "--all", "--preset", "all")
	if err := l.sameRows(ks...); err != nil {
		f.t.Fatalf("%s: %v", when, err)
	}
	return l
}

// cacheFiles are the files abacus keeps its reads in (docs/where-abacus-writes.md).
func (f *fleet) cacheFiles() (dir string, files []string) {
	f.t.Helper()
	dir = filepath.Join(f.home, "s", "abacus", "workspace-cache")
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			files = append(files, p)
		}
		return err
	})
	if err != nil || len(files) == 0 {
		f.t.Fatalf("no cache files in %s: %v", dir, err)
	}
	return dir, files
}

// eventually waits for ok.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(scaleWait); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("gave up waiting for %s", what)
		}
	}
}
