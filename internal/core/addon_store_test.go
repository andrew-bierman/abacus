package core

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A legacy copy under <ToolsDir>/<hash>/<name> (the old embedded layout) is reused
// instead of downloaded, when its marker hash still matches the file.
func TestReuseLegacyCopy(t *testing.T) {
	root := t.TempDir()
	t.Setenv(ToolsDirEnv, root)
	dir := filepath.Join(root, "0123456789abcdef")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "bd")
	if err := os.WriteFile(p, []byte("#!/bin/sh\necho legacy bd\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeAtomic(markerOf(p), []byte("v1 "+mustHash(p)+" "+itoa(fi.Size())+" "+itoa(fi.ModTime().UnixNano())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := reuseLegacyCopy(context.Background(), "bd")
	if err != nil || got == "" {
		t.Fatalf("reuseLegacyCopy = %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(root, "addons", "bd", "bd")); err != nil {
		t.Fatalf("legacy copy not installed as an add-on: %v", err)
	}
	// A tampered file is re-verified (the marker is rewritten), not rejected:
	// the marker is a cache, the file itself is the truth.
	if err := os.WriteFile(p, []byte("tampered"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := reuseLegacyCopy(context.Background(), "bd"); got == "" || err != nil {
		t.Fatalf("tampered legacy copy not re-verified: %q, %v", got, err)
	}
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
