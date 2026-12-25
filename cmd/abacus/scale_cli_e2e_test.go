package main

import (
	"context"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
)

// A few hundred workspaces: the first command reads each tracker once, later processes read none, and a change to
// one tracker costs one read.
func TestScaleManyWorkspacesAreReadOnce(t *testing.T) {
	t.Parallel()
	f := newFleet(t, 300, 4)
	type workspaces struct {
		Workspaces []struct {
			Name  string `json:"name"`
			State string `json:"state"`
			Tasks int    `json:"tasks"`
		} `json:"workspaces"`
		Totals struct {
			Total  int `json:"total"`
			Closed int `json:"closed"`
		} `json:"totals"`
	}
	check := func(when string, total, closed int) {
		t.Helper()
		var w workspaces
		f.json(&w, "workspaces")
		if len(w.Workspaces) != len(f.trackers) || w.Totals.Total != total || w.Totals.Closed != closed {
			t.Fatalf("%s: %d workspaces, totals %+v, want %d workspaces, %d tasks, %d closed", when, len(w.Workspaces), w.Totals, len(f.trackers), total, closed)
		}
		for _, p := range w.Workspaces {
			i := slices.IndexFunc(f.trackers, func(k *tracker) bool { return k.name == p.Name })
			if i < 0 || p.State != "ready" || p.Tasks != len(f.trackers[i].tasks) {
				t.Fatalf("%s: %+v", when, p)
			}
		}
	}
	check("cold", 1200, 300)
	f.wantReads("cold", f.trackers...)

	check("warm", 1200, 300)
	f.wantList("warm", f.trackers...)
	if _, err := f.output("tasks", "summary", "--all"); err != nil {
		t.Fatal(err)
	}
	f.wantReads("warm")

	// one edit, one add and one remove in one tracker
	k := f.trackers[137]
	k.tasks[0].Title, k.tasks[1].Status = "renamed outside abacus", "closed" // the second one was blocking the third
	k.tasks = append(k.tasks[:3:3], fxTask{ID: "fx-new", Title: "added outside abacus", Status: "open"})
	k.commit()
	f.wantList("one tracker changed", f.trackers...)
	f.wantReads("one tracker changed", k)
	check("after the change", 1200, 300)
	f.wantReads("after the change")
}

// Several commands started at once over one empty cache all answer in full, and leave a cache the next one can use.
// The same holds while trackers change under them: what is kept is never an old read under a new fingerprint.
func TestScaleConcurrentCommandsShareTheCache(t *testing.T) {
	t.Parallel()
	f := newFleet(t, 60, 4)
	const procs = 5
	run := func(rounds int) {
		t.Helper()
		var wg sync.WaitGroup
		errs := make([]error, procs)
		for i := range procs {
			wg.Go(func() {
				for range rounds {
					if errs[i] != nil {
						return
					}
					_, errs[i] = f.output("tasks", "list", "--all", "--preset", "all", "--json")
				}
			})
		}
		if rounds > 1 {
			for i := range 60 {
				k := f.trackers[i%12]
				k.tasks[0].Title = "written while others read, " + strings.Repeat("x", i)
				k.commit()
			}
		}
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	run(1)
	for _, k := range f.trackers {
		if n := f.calls("export")[k.dir]; n < 1 || n > procs {
			t.Fatalf("%s was read %d times by %d commands", k.name, n, procs)
		}
	}
	f.forget()
	f.wantList("after a shared cold read", f.trackers...)
	f.wantReads("after a shared cold read")

	run(4)
	f.wantList("after changes under readers", f.trackers...)
	f.forget()
	f.wantList("settled", f.trackers...)
	f.wantReads("settled")
}

// Cache files that were cut short, emptied or overwritten are read again from the trackers and repaired, never
// shown and never fatal.
func TestScaleDamagedCacheRecovers(t *testing.T) {
	t.Parallel()
	f := newFleet(t, 40, 4)
	f.wantList("cold", f.trackers...)
	f.wantReads("cold", f.trackers...)

	damage := []func([]byte) []byte{
		func([]byte) []byte { return nil },
		func(b []byte) []byte { return b[:len(b)/2] },
		func(b []byte) []byte { return append([]byte("\x00\xff\x00garbage"), b...) },
		func([]byte) []byte { return []byte("null") },
		func([]byte) []byte { return []byte("{}") },
		func([]byte) []byte { return []byte(`[{"snapshot":7}]`) },
	}
	dir, files := f.cacheFiles()
	for i, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, damage[i%len(damage)](b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f.wantList("damaged", f.trackers...)
	f.wantReads("damaged", f.trackers...)
	f.wantList("repaired", f.trackers...)
	f.wantReads("repaired")

	// a cache folder that cannot be one: slower, not wrong
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.wantList("no cache folder", f.trackers...)
	f.wantReads("no cache folder", f.trackers...)
}

// A first read that is killed or interrupted part way keeps what it had read: the next command reads the rest.
func TestScaleInterruptedFirstReadResumes(t *testing.T) {
	t.Parallel()
	for name, sig := range map[string]os.Signal{"kill": syscall.SIGKILL, "interrupt": os.Interrupt} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFleet(t, 60, 4)
			held := []*tracker{f.trackers[5], f.trackers[23], f.trackers[41]} // fewer than the readers, so the rest go on
			for _, k := range held {
				k.set("hold", true)
			}
			ctx, cancel := context.WithTimeout(context.Background(), scaleWait)
			defer cancel()
			c := f.cmd(ctx, "workspaces", "--json")
			if err := c.Start(); err != nil {
				t.Fatal(err)
			}
			eventually(t, "every tracker that does not hang", func() bool { return len(f.calls("served")) == len(f.trackers)-len(held) })
			eventually(t, "the hung trackers to be started", func() bool { return len(f.calls("export")) == len(f.trackers) })
			if err := c.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			_ = c.Wait() // how it ends is not what this is about
			for _, k := range held {
				k.set("hold", false)
			}
			// a stand-in left behind by a killed abacus ends now, and must not be counted as the next command's
			f.forget()
			f.wantList("resumed", f.trackers...)
			got := f.calls("export")
			for _, k := range held {
				if got[k.dir] != 1 {
					t.Errorf("%s was not read before the interruption and was read %d times after it", k.name, got[k.dir])
				}
			}
			// 8 readers: at most that many trackers were served but not yet kept when the signal came
			if len(got) > 8 {
				t.Errorf("%d trackers were read again; only the %d unread ones, and any in flight, should be", len(got), len(held))
			}
			f.forget()
			f.wantList("warm", f.trackers...)
			f.wantReads("warm")
		})
	}
}

// One tracker that hangs and one that fails cost two warnings: every other workspace is listed and kept, and the
// hung one is read as soon as it answers. This waits for the real limit of one tracker's read (30 seconds).
func TestScaleHungTrackerIsOneWarning(t *testing.T) {
	t.Parallel()
	f := newFleet(t, 30, 4)
	hung, broken := f.trackers[29], f.trackers[28] // the newest are read first
	hung.set("hold", true)
	broken.set("fail", true)
	good := f.trackers[:28]
	l := f.wantList("one hung, one broken", good...)
	for _, k := range []*tracker{hung, broken} {
		if !slices.ContainsFunc(l.Warnings, func(w string) bool { return strings.HasPrefix(w, k.name+": ") }) {
			t.Errorf("no warning names %s: %q", k.name, l.Warnings)
		}
	}
	f.wantReads("one hung, one broken", f.trackers...)

	hung.set("hold", false)
	f.wantList("the hung one answers", append(slices.Clone(good), hung)...)
	got := f.calls("export")
	delete(got, broken.dir) // whether a failure is tried again is the memo's business
	if len(got) != 1 || got[hung.dir] != 1 {
		t.Errorf("want only %s read again, got %v", hung.name, got)
	}

	broken.set("fail", false)
	broken.commit()
	f.forget()
	f.wantList("the broken one is repaired", f.trackers...)
	f.wantReads("the broken one is repaired", broken)
}

// One tracker of 20,000 tasks from the command line: one read, every task once, and filters that agree with it.
func TestScaleLargeTrackerFromTheCommandLine(t *testing.T) {
	t.Parallel()
	const n = 20000
	f := newFleet(t, 1, n)
	k := f.trackers[0]
	before := filesIn(t, k.dir)
	list := func(args ...string) listing {
		t.Helper()
		var l listing
		f.json(&l, append([]string{"tasks", "list", "--tracker", k.dir}, args...)...)
		f.wantReads(strings.Join(args, " "), k)
		if l.Total != n || l.Matched != len(l.Rows) {
			t.Fatalf("%v: matched %d of %d with %d rows", args, l.Matched, l.Total, len(l.Rows))
		}
		return l
	}
	seen := map[string]bool{}
	for _, r := range list("--preset", "all").Rows {
		seen[r.ID] = true
	}
	for _, x := range k.tasks {
		if !seen[x.ID] {
			t.Fatalf("%s is not listed", x.ID)
		}
	}
	if len(seen) != n {
		t.Fatalf("%d ids listed, want %d", len(seen), n)
	}
	closed := list("--preset", "all", "--query", "status:closed")
	if len(closed.Rows) != n/4 || slices.ContainsFunc(closed.Rows, func(r row) bool { return r.Status != "closed" }) {
		t.Errorf("status:closed matched %d, want %d closed ones", len(closed.Rows), n/4)
	}
	if one := list("--preset", "all", "--query", "19999"); len(one.Rows) != 1 || one.Rows[0].ID != "fx-19999" {
		t.Errorf("one task's number matched %d rows", len(one.Rows))
	}
	if left := filesIn(t, k.dir); !slices.Equal(left, before) {
		t.Errorf("reading changed the files of the project: %v, before %v", left, before)
	}
}
