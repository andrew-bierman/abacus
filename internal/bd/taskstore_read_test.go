//go:build !windows

package bd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/andrew-bierman/taskstore"

	"github.com/andrew-bierman/abacus/internal/taskview"
)

// A fake `br` that lists two tasks, one blocked by the other: storeExport must yield JSONL that taskview.Parse reads.
func TestStoreExportParses(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "br")
	body := `#!/bin/sh
echo '[{"id":"a-1","title":"First","status":"open","priority":1,"issue_type":"task","labels":["x"],"updated_at":"2026-12-01T10:00:00Z"},{"id":"a-2","title":"Second","status":"open","priority":2,"dependencies":[{"depends_on_id":"a-1","type":"blocks"}]}]'
`
	if err := os.WriteFile(fake, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := storeExport(context.Background(), taskstore.AdapterBRSQLite, dir, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := taskview.Parse(bytes.NewReader(out), time.Now(), "t")
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Issues) != 2 || snap.Issues[1].ID != "a-2" || len(snap.Issues[1].Deps) != 1 {
		t.Fatalf("unexpected snapshot: %+v", snap.Issues)
	}
}

func TestReaderAdapterDefaultIsBD(t *testing.T) {
	if readerAdapter("") != "" || readerAdapter("bd") != "" || readerAdapter("br") != taskstore.AdapterBRSQLite {
		t.Fatal("unset and bd must keep the bd path")
	}
}
