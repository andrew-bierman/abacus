package trackerstore

import (
	"context"
	"testing"

	"github.com/andrew-bierman/taskstore"
	"os"
	"path/filepath"
)

func TestResolveDefaultsToFiles(t *testing.T) {
	t.Setenv("ABACUS_TRACKER_ADAPTER", "")
	t.Setenv("ABACUS_TRACKER_COMMAND", "")
	dir := t.TempDir()
	cfg, err := Resolve(dir)
	if err != nil {
		t.Fatal(err)
	}
	if string(cfg.Adapter) != "files" || !cfg.ReadOnly {
		t.Errorf("got %+v, want files read-only", cfg)
	}
	if cfg.Files == nil || cfg.Files.Dir != filepath.Join(dir, ".tasks") {
		t.Errorf("files dir = %+v", cfg.Files)
	}
}

func TestResolveDetectsBeadsAndTickets(t *testing.T) {
	t.Setenv("ABACUS_TRACKER_ADAPTER", "")
	t.Setenv("ABACUS_TRACKER_COMMAND", "")
	d1 := t.TempDir()
	_ = os.Mkdir(filepath.Join(d1, ".beads"), 0o750)
	if cfg, _ := Resolve(d1); string(cfg.Adapter) != "bd-dolt" {
		t.Errorf("beads: got %s", cfg.Adapter)
	}
	d2 := t.TempDir()
	_ = os.Mkdir(filepath.Join(d2, ".tickets"), 0o750)
	if cfg, _ := Resolve(d2); string(cfg.Adapter) != "tk" {
		t.Errorf("tickets: got %s", cfg.Adapter)
	}
}

func TestFilesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ABACUS_TRACKER_ADAPTER", "files")
	cfg, err := Resolve(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ReadOnly = false // writes need a writable store; abacus reads stay read-only
	store, err := taskstore.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	created, err := store.Create(context.Background(), mustCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == "" {
		t.Fatal("no id")
	}
	got, err := store.Get(context.Background(), created.ID)
	if err != nil || got.Title != "round trip" {
		t.Fatalf("get: %v %+v", err, got)
	}
	if fp, err := Fingerprint(context.Background(), dir); err != nil || fp == "" {
		t.Fatalf("fingerprint: %q %v", fp, err)
	}
}
