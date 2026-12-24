//go:build !unix

package core_test

import (
	"os"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// On builds that cannot check directory ownership and permissions, a directory that looks
// private must still be refused so tracker switching never silently trusts it.
func TestNonUnixUntrustedDirRefusesEveryDirectory(t *testing.T) {
	dir := t.TempDir()
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	const reason = "ownership and directory permissions cannot be verified on this build"
	for _, uid := range []int{0, 1000, -1} {
		if why := core.UntrustedDir(fi, uid); why != reason {
			t.Errorf("UntrustedDir(uid=%d) = %q, want %q", uid, why, reason)
		}
	}

	if err := os.Chmod(dir, 0o777); err == nil {
		fi, err = os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if why := core.UntrustedDir(fi, 1000); why != reason {
			t.Errorf("UntrustedDir on world-writable directory = %q, want %q", why, reason)
		}
	}
}
