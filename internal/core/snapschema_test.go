package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A saved copy is trusted by its schema and the tracker's fingerprint, not by the build that wrote it; a file of
// another schema is a miss for every read, so a change of shape never decodes into the wrong thing.
func TestSnapshotFileSchemaDecidesTrustNotTheBuild(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cache")
	old := DiskSnapshotStore{Dir: dir, Version: "0.20.6"}
	snap := TaskSnapshot{Tracker: "a", Issues: []TaskIssue{{ID: "t-1", Status: "open"}}}
	old.Save("/w/a", "fp", snap)

	upgraded := DiskSnapshotStore{Dir: dir, Version: "0.21.0"}
	if got, ok := upgraded.Load("/w/a", "fp"); !ok || len(got.Issues) != 1 {
		t.Fatalf("a new build did not reuse the saved copy: ok %v", ok)
	}
	if _, ok := upgraded.Load("/w/a", "other"); ok {
		t.Error("a moved fingerprint was reused")
	}

	p := upgraded.path("/w/a")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	next := strings.Replace(string(b), `"v":2,`, `"v":3,`, 1)
	if next == string(b) {
		t.Fatalf("file has no schema field: %.60s", b)
	}
	if err := os.WriteFile(p, []byte(next), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := upgraded.Load("/w/a", "fp"); ok {
		t.Error("a file of another schema was trusted")
	}
	if _, ok := LastGood(nil, upgraded); ok {
		t.Error("a file of another schema was painted first")
	}
}
