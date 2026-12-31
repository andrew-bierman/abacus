package packs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadAndPreview(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "demo")
	_ = os.MkdirAll(dir, 0o750)
	_ = os.WriteFile(filepath.Join(dir, "pack.json"), []byte(`{"name":"demo","tracker":"files","addons":["tk"]}`), 0o600)
	m, err := Load(root, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if m.Tracker != "files" || len(m.Addons) != 1 {
		t.Fatalf("bad manifest: %+v", m)
	}
	if got := Preview(m); got == "" {
		t.Fatal("empty preview")
	}
	if _, err := Load(root, "nope"); err == nil {
		t.Fatal("want error for missing pack")
	}
	names, err := List(root)
	if err != nil || len(names) != 1 || names[0] != "demo" {
		t.Fatalf("list: %v %v", names, err)
	}
}
