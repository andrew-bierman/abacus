package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/testhome"
)

func stage(t *testing.T, mtime time.Time) string {
	t.Helper()
	root := t.TempDir()
	for _, f := range []struct{ name, body string }{{"pkg/b", "bee"}, {"pkg/a", "ay"}, {"pkg/sub/c", "see"}} {
		p := filepath.Join(root, f.name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(f.body), 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(p, mtime, mtime)
	}
	return root
}

func archive(t *testing.T, dir string) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := write(&b, dir, "pkg", time.Unix(1700000000, 0).UTC()); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// Two checkouts with different file times, in different directories, give byte-identical archives.
func TestSameFilesGiveTheSameBytes(t *testing.T) {
	a := archive(t, stage(t, time.Unix(1, 0)))
	b := archive(t, stage(t, time.Now()))
	if sha256.Sum256(a) != sha256.Sum256(b) {
		t.Fatal("archives differ")
	}
}

func TestEntriesAreSortedAndCarryNoTimeOrOwner(t *testing.T) {
	zr, err := gzip.NewReader(bytes.NewReader(archive(t, stage(t, time.Now()))))
	if err != nil {
		t.Fatal(err)
	}
	if !zr.ModTime.IsZero() || zr.Name != "" {
		t.Errorf("gzip header carries a time or name: %v %q", zr.ModTime, zr.Name)
	}
	tr := tar.NewReader(zr)
	var names []string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
		if !h.ModTime.Equal(time.Unix(1700000000, 0)) || h.Uid != 0 || h.Gid != 0 || h.Uname != "" || h.Gname != "" {
			t.Errorf("%s: mtime %v uid %d gid %d uname %q", h.Name, h.ModTime, h.Uid, h.Gid, h.Uname)
		}
	}
	want := []string{"pkg/", "pkg/a", "pkg/b", "pkg/sub/", "pkg/sub/c"}
	if len(names) != len(want) {
		t.Fatalf("names %v", names)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Errorf("entry %d = %q, want %q", i, names[i], want[i])
		}
	}
}

func TestSymlinksAreRefused(t *testing.T) {
	root := stage(t, time.Now())
	if err := os.Symlink("a", filepath.Join(root, "pkg", "link")); err != nil {
		t.Skip("no symlinks")
	}
	if err := write(io.Discard, root, "pkg", time.Unix(0, 0)); err == nil {
		t.Fatal("a symlink must be refused")
	}
}

// Tests run with an isolated HOME and XDG_* dirs (see internal/testhome).
func TestMain(m *testing.M) { os.Exit(testhome.Isolate(m)) }
