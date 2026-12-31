package core

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func makeTarGz(t *testing.T, member string, body []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: member, Mode: 0o700, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// ensureAddonsDir creates <ToolsDir>/addons (0700) on a fresh ToolsDir.
func TestEnsureAddonsDirOnFreshToolsDir(t *testing.T) {
	root := t.TempDir()
	t.Setenv(ToolsDirEnv, root)
	if err := ensureAddonsDir(root); err != nil {
		t.Fatalf("ensureAddonsDir: %v", err)
	}
	fi, err := os.Stat(filepath.Join(root, "addons"))
	if err != nil || !fi.IsDir() || fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("addons dir = %v %v", fi, err)
	}
}

// extractMember into a brand-new ToolsDir must create <ToolsDir>/addons itself.
func TestExtractMemberCreatesAddonsDirOnFreshToolsDir(t *testing.T) {
	root := t.TempDir()
	t.Setenv(ToolsDirEnv, root)
	archive := makeTarGz(t, "bd", []byte("#!/bin/sh\necho hi\n"))
	archivePath := filepath.Join(root, "asset.tar.gz")
	if err := os.WriteFile(archivePath, archive, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := extractMember(archivePath, AddonAsset{Asset: "asset.tar.gz", Member: "bd"})
	if err != nil {
		t.Fatalf("extractMember on fresh ToolsDir: %v", err)
	}
	b, err := os.ReadFile(out)
	if err != nil || string(b) != "#!/bin/sh\necho hi\n" {
		t.Fatalf("extracted = %q, %v", b, err)
	}
}
