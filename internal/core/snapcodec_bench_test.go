package core_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// benchSnapshot is a tracker of n tasks shaped like a real one: about two thirds of its bytes are free text.
func benchSnapshot(name string, n int) core.TaskSnapshot {
	at := time.Date(2026, 1, 2, 3, 4, 5, 600, time.UTC)
	text := strings.Repeat("What is wrong, how to see it, and \"what\" was tried.\n", 8)
	is := make([]core.TaskIssue, n)
	for i := range is {
		is[i] = core.TaskIssue{ID: fmt.Sprintf("%s-%d", name, i), Title: "A task with a title of the usual length", Description: text,
			Notes: "seen twice\nsince the upgrade", Status: "open", Priority: i % 5, Type: "task", Assignee: "fixture-user", Labels: []string{"ui", "backend"},
			CreatedAt: at, UpdatedAt: at.Add(time.Duration(i) * time.Minute), Deps: []core.TaskDep{{DependsOn: fmt.Sprintf("%s-%d", name, i/2), Type: "blocks"}},
			Comments: []core.TaskComment{{Author: "fixture-user", Text: "looked at it", CreatedAt: at}}}
	}
	return core.TaskSnapshot{Tracker: name, Root: "/w/" + name, ReadAt: at, Issues: is}
}

func BenchmarkDiskSnapshotLoad(b *testing.B) {
	disk := core.DiskSnapshotStore{Dir: filepath.Join(b.TempDir(), "cache"), Version: "t"}
	disk.Save("/w/a", "fp", benchSnapshot("a", 5000))
	b.ReportAllocs()
	for b.Loop() {
		if _, ok := disk.Load("/w/a", "fp"); !ok {
			b.Fatal("not kept")
		}
	}
}

func BenchmarkDiskSnapshotSave(b *testing.B) {
	disk := core.DiskSnapshotStore{Dir: filepath.Join(b.TempDir(), "cache"), Version: "t"}
	snap := benchSnapshot("a", 200)
	b.ReportAllocs()
	for b.Loop() {
		disk.Save("/w/a", "fp", snap)
	}
}

// BenchmarkLastGoodCold is the first paint of a process that has read nothing yet: 100 workspaces, all from disk.
func BenchmarkLastGoodCold(b *testing.B) {
	disk := core.DiskSnapshotStore{Dir: filepath.Join(b.TempDir(), "cache"), Version: "t"}
	for w := range 100 {
		disk.Save(fmt.Sprintf("/w/%d", w), "fp", benchSnapshot(fmt.Sprintf("p%d", w), 200))
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, ok := core.LastGood(nil, disk); !ok {
			b.Fatal("nothing kept")
		}
	}
}

// BenchmarkLastGoodColdSlim is the same for `serve`, which shows no free text.
func BenchmarkLastGoodColdSlim(b *testing.B) {
	disk := core.DiskSnapshotStore{Dir: filepath.Join(b.TempDir(), "cache"), Version: "t"}
	for w := range 100 {
		disk.Save(fmt.Sprintf("/w/%d", w), "fp", benchSnapshot(fmt.Sprintf("p%d", w), 200))
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, ok := core.LastGood(nil, core.SlimReads(disk)); !ok {
			b.Fatal("nothing kept")
		}
	}
}
