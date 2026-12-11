//go:build !unix

package bd

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestPlatformSafeguardBeadsLiveRead(t *testing.T) {
	root, manifest := trackerWithManifest(t, "manifest-before.txt", embeddedMeta)
	if data, err := os.ReadFile(manifest); err != nil || len(data) == 0 {
		t.Fatalf("ordinary manifest read: %d bytes, %v", len(data), err)
	}

	assertRefusal := func(operation string, err error) {
		t.Helper()
		if !errors.Is(err, core.ErrNoFingerprint) || !errors.Is(err, errors.ErrUnsupported) ||
			errors.Is(err, core.ErrFingerprintFailed) || !strings.Contains(err.Error(), "nonblocking, no-follow Beads live-state reads") {
			t.Errorf("%s: %v, want a permanent guarded-read refusal", operation, err)
		}
	}
	if f, err := openLiveState(manifest); f != nil {
		f.Close()
		t.Error("guarded open returned a file")
	} else {
		assertRefusal("openLiveState", err)
	}
	if data, err := readSmall(manifest, 8<<10); data != nil {
		t.Error("guarded read returned manifest data")
	} else {
		assertRefusal("readSmall", err)
	}
	if fingerprint, err := New(Options{Dir: root}).Fingerprint(context.Background()); fingerprint != "" {
		t.Error("Fingerprint returned a hash")
	} else {
		assertRefusal("Fingerprint", err)
	}
}
