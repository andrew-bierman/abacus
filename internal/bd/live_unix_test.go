//go:build unix

package bd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestFingerprintMovesOnAWriteAndNotOnARead(t *testing.T) {
	root, mp := trackerWithManifest(t, "manifest-before.txt", embeddedMeta)
	m := New(Options{Dir: root})
	a, err := m.Fingerprint(context.Background())
	if err != nil || a == "" {
		t.Fatalf("%q %v", a, err)
	}
	// A read leaves the manifest alone (only the mtime of other files moves): the same fingerprint.
	if b, _ := m.Fingerprint(context.Background()); b != a {
		t.Errorf("a read changed the fingerprint: %q != %q", b, a)
	}
	after, _ := os.ReadFile(filepath.Join("testdata", "manifest-after.txt"))
	if err := os.WriteFile(mp, after, 0o600); err != nil {
		t.Fatal(err)
	}
	if c, _ := m.Fingerprint(context.Background()); c == a || c == "" {
		t.Errorf("a write (the real manifest after an update) must change the fingerprint: %q vs %q", c, a)
	}
}

func TestFingerprintRefusesWhatItCannotTrust(t *testing.T) {
	for name, meta := range map[string]string{
		"server mode":  `{"dolt_mode":"server","dolt_database":"hs"}`,
		"no mode":      `{"dolt_database":"hs"}`,
		"path in name": `{"dolt_mode":"embedded","dolt_database":"../../etc"}`,
		"empty name":   `{"dolt_mode":"embedded","dolt_database":""}`,
		"not json":     `nope`,
	} {
		root, _ := trackerWithManifest(t, "manifest-before.txt", meta)
		if _, err := New(Options{Dir: root}).Fingerprint(context.Background()); !errors.Is(err, core.ErrNoFingerprint) {
			t.Errorf("%s: %v, want ErrNoFingerprint", name, err)
		}
	}
	if _, err := New(Options{Dir: t.TempDir()}).Fingerprint(context.Background()); !errors.Is(err, core.ErrNoFingerprint) {
		t.Errorf("no tracker: %v", err)
	}
	root, mp := trackerWithManifest(t, "manifest-before.txt", embeddedMeta)
	_ = os.WriteFile(mp, nil, 0o600)
	if _, err := New(Options{Dir: root}).Fingerprint(context.Background()); !errors.Is(err, core.ErrNoFingerprint) {
		t.Errorf("empty manifest: %v", err)
	}
	_ = os.WriteFile(mp, make([]byte, 9<<10), 0o600)
	if _, err := New(Options{Dir: root}).Fingerprint(context.Background()); !errors.Is(err, core.ErrNoFingerprint) {
		t.Errorf("oversized manifest: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := New(Options{Dir: root}).Fingerprint(ctx); err == nil {
		t.Error("a cancelled context stops the read")
	}
	var _ core.TaskFingerprinter = New(Options{})
}

// A manifest that is a FIFO would block an open for ever: it is refused on its type, before any open,
// and promptly. Symlinks, directories and oversize files are refused too; a plain I/O failure is a
// different error, so the caller backs off instead of giving up on cheap checks.
func TestFingerprintRefusesNonRegularManifests(t *testing.T) {
	for name, make := range map[string]func(path string, t *testing.T){
		"fifo": func(p string, t *testing.T) {
			_ = os.Remove(p)
			if err := syscall.Mkfifo(p, 0o600); err != nil {
				t.Skip("no mkfifo here")
			}
		},
		"symlink": func(p string, t *testing.T) {
			real := p + ".real"
			_ = os.Rename(p, real)
			if err := os.Symlink(real, p); err != nil {
				t.Fatal(err)
			}
		},
		"directory": func(p string, t *testing.T) { _ = os.Remove(p); _ = os.Mkdir(p, 0o700) },
		"oversize":  func(p string, t *testing.T) { _ = os.WriteFile(p, make8k(), 0o600) },
	} {
		root, mp := trackerWithManifest(t, "manifest-before.txt", embeddedMeta)
		make(mp, t)
		done := make1(New(Options{Dir: root}))
		select {
		case err := <-done:
			if !errors.Is(err, core.ErrNoFingerprint) {
				t.Errorf("%s: %v, want ErrNoFingerprint", name, err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: Fingerprint did not return: a non-regular manifest blocked it", name)
		}
	}
}

func make8k() []byte { return make([]byte, 9<<10) }

func make1(m *Module) chan error {
	ch := make(chan error, 1)
	go func() { _, err := m.Fingerprint(context.Background()); ch <- err }()
	return ch
}

func TestFingerprintRefusesASymlinkedMetadataAndReportsIOFailureApart(t *testing.T) {
	root, _ := trackerWithManifest(t, "manifest-before.txt", embeddedMeta)
	meta := filepath.Join(root, ".beads", "metadata.json")
	real := meta + ".real"
	_ = os.Rename(meta, real)
	if err := os.Symlink(real, meta); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Options{Dir: root}).Fingerprint(context.Background()); !errors.Is(err, core.ErrNoFingerprint) {
		t.Errorf("a symlinked metadata.json: %v", err)
	}
	if os.Geteuid() == 0 {
		t.Skip("root reads anything")
	}
	root, mp := trackerWithManifest(t, "manifest-before.txt", embeddedMeta)
	if err := os.Chmod(mp, 0); err != nil {
		t.Fatal(err)
	}
	_, err := New(Options{Dir: root}).Fingerprint(context.Background())
	if !errors.Is(err, core.ErrFingerprintFailed) || errors.Is(err, core.ErrNoFingerprint) {
		t.Errorf("an unreadable manifest is a failed read, not 'no fingerprint': %v", err)
	}
}
