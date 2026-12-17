package serve

import (
	"context"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

type countedSource struct {
	fp    string
	reads int
}

func (s *countedSource) Snapshot(context.Context) (core.TaskSnapshot, error) {
	s.reads++
	return core.TaskSnapshot{Issues: []core.TaskIssue{{ID: "t-1", Description: "the text"}}}, nil
}
func (s *countedSource) Fingerprint(context.Context) (string, error) { return s.fp, nil }

// A detail of an unchanged tracker is answered from the kept copy, text whole; a changed one, one with no
// fingerprint, and a run with no store are read.
func TestSnapshotKeptReadsOnlyAChangedTracker(t *testing.T) {
	store := core.DiskSnapshotStore{Dir: t.TempDir()}
	src := &countedSource{fp: "a"}
	proj := core.Project{Name: "p", Dir: "/w/p"}
	read := func(st core.SnapshotStore, reads int) {
		t.Helper()
		snap, err := snapshotKept(context.Background(), st, proj, src)
		if err != nil || len(snap.Issues) != 1 || snap.Issues[0].Description != "the text" {
			t.Fatalf("%v %+v", err, snap)
		}
		if src.reads != reads {
			t.Fatalf("reads %d, want %d", src.reads, reads)
		}
	}
	read(store, 1)
	read(store, 1)
	src.fp = "b"
	read(store, 2)
	src.fp = ""
	read(store, 3)
	read(store, 4)
	read(nil, 5)
}
