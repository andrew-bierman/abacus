package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// trackerAbove is the nearest .beads in dir or a folder above it, or "". The real bd looks for its tracker upwards
// from where it runs, whatever HOME says: below a real tracker, a test's `bd import` would write to that one. A
// linked git worktree (.git is a file) counts too, because bd uses the main checkout's tracker there.
func trackerAbove(dir string) string {
	for {
		if p := filepath.Join(dir, ".beads"); exists(p) {
			return p
		}
		if fi, err := os.Lstat(filepath.Join(dir, ".git")); err == nil && fi.Mode().IsRegular() {
			return filepath.Join(dir, ".git")
		}
		up := filepath.Dir(dir)
		if up == dir {
			return ""
		}
		dir = up
	}
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func TestScaleTrackerAboveSeesEveryParent(t *testing.T) {
	base := t.TempDir()
	deep := filepath.Join(base, "a", "b")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	above := filepath.Join(base, ".beads") // a bare folder is enough to stay away
	if err := os.Mkdir(above, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := trackerAbove(deep); got != above {
		t.Errorf("trackerAbove = %q, want %q", got, above)
	}
}

// The stand-in bd is only as good as its likeness: the same tasks in a tracker the real bd makes must have the same
// store layout and record fields, a manifest that moves on a write and not on a read, and the same list in abacus.
// It skips without bd and git, and whenever the temp folder is below any tracker (then set TMPDIR to one that is not).
func TestScaleFakeMatchesRealBd(t *testing.T) {
	if testing.Short() {
		t.Skip("-short")
	}
	bd, err := exec.LookPath("bd")
	if err != nil {
		t.Skip("bd is not installed")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if p := trackerAbove(base); p != "" { // before any bd command
		t.Skipf("the temp folder is below a tracker (%s), which bd would use: set TMPDIR elsewhere", p)
	}

	f := newFleet(t, 1, 12)
	fake := f.trackers[0]
	real := &fleet{t: t, bin: f.bin, bd: bd, root: filepath.Join(base, "tree"), home: filepath.Join(base, "home")}
	proj := filepath.Join(real.root, fake.name)
	for _, d := range []string{proj, real.home} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	run := func(name string, args ...string) []byte {
		t.Helper()
		c := exec.Command(name, args...)
		c.Dir = proj
		c.Env = []string{"HOME=" + real.home, "XDG_CONFIG_HOME=" + real.home + "/c", "XDG_STATE_HOME=" + real.home + "/s", "XDG_DATA_HOME=" + real.home + "/d",
			"BEADS_ACTOR=fixture-user", "BD_DISABLE_METRICS=1", "DO_NOT_TRACK=1", "PATH=" + filepath.Dir(git) + ":/usr/bin:/bin"}
		var stderr bytes.Buffer
		c.Stderr = &stderr
		out, err := c.Output()
		if err != nil { // nothing may run after a command that failed, an init above all
			t.Fatalf("%s %v: %v\n%s%s", filepath.Base(name), args, err, out, &stderr)
		}
		return out
	}
	var version struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(run(bd, "--readonly", "version", "--json"), &version); err != nil || version.Version != "1.3.4" {
		t.Skipf("the stand-in copies bd 1.3.4, this is %q", version.Version)
	}
	run(git, "init", "-q", ".")
	run(bd, "init", "--non-interactive", "--prefix", "fx", "--quiet")
	metaPath := filepath.Join(proj, ".beads", "metadata.json")
	if !exists(metaPath) {
		t.Fatal("bd init made no tracker here: stopping before anything is written elsewhere")
	}

	type meta struct {
		Backend string `json:"backend"`
		Mode    string `json:"dolt_mode"`
		DB      string `json:"dolt_database"`
	}
	metaOf := func(dir string) (m meta) {
		b, err := os.ReadFile(filepath.Join(dir, ".beads", "metadata.json"))
		if err != nil || json.Unmarshal(b, &m) != nil {
			t.Fatalf("metadata of %s: %v: %s", dir, err, b)
		}
		return m
	}
	manifest := func(dir string) string {
		b, err := os.ReadFile(filepath.Join(dir, ".beads", "embeddeddolt", metaOf(dir).DB, ".dolt", "noms", "manifest"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if r, k := metaOf(proj), metaOf(fake.dir); r.Backend != k.Backend || r.Mode != k.Mode {
		t.Errorf("metadata: real %+v, stand-in %+v", r, k)
	}

	var lines []byte
	for _, x := range fake.tasks {
		lines = append(lines, x.line()...)
	}
	seed := filepath.Join(base, "seed.jsonl")
	if err := os.WriteFile(seed, lines, 0o600); err != nil {
		t.Fatal(err)
	}
	before := manifest(proj)
	run(bd, "-C", proj, "import", seed)
	after := manifest(proj)
	if before == after {
		t.Error("a write did not move the manifest")
	}
	if r, k := strings.Split(after, ":"), strings.Split(manifest(fake.dir), ":"); len(r) < 5 || r[0] != k[0] || r[1] != k[1] || len(r[3]) != len(k[3]) {
		t.Errorf("manifest: real %q, stand-in %q", r, k)
	}

	records := func(b []byte) map[string]map[string]any {
		out := map[string]map[string]any{}
		for l := range bytes.Lines(b) {
			var m map[string]any
			if err := json.Unmarshal(l, &m); err != nil {
				t.Fatalf("%v: %s", err, l)
			}
			id, _ := m["id"].(string)
			out[id] = m
		}
		return out
	}
	got, want := records(run(bd, "-C", proj, "--readonly", "export")), records(lines)
	if manifest(proj) != after {
		t.Error("a read moved the manifest")
	}
	if len(got) != len(want) {
		t.Errorf("the real export holds %d records, want %d", len(got), len(want))
	}
	for id, w := range want {
		for field, v := range w {
			g, ok := got[id][field]
			if !ok {
				t.Errorf("%s: the real export has no %q", id, field)
			} else if slices.Contains([]string{"_type", "title", "status", "priority", "issue_type", "dependency_count"}, field) && g != v {
				t.Errorf("%s: %s is %v in the real export, %v in the stand-in's", id, field, g, v)
			}
		}
	}
	real.wantList("the real bd", fake)
	f.wantList("the stand-in", fake)
}
