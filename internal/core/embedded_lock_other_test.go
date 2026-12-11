//go:build !unix

package core

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/embedtools/embedtest"
)

func TestPlatformSafeguardEmbeddedCacheRefusesPreparation(t *testing.T) {
	for _, name := range []string{"cold", "preexisting"} {
		t.Run(name, func(t *testing.T) {
			set := embedtest.Standard()
			t.Cleanup(SetEmbeddedForTest(set.FS))
			root := filepath.Join(t.TempDir(), "tools")
			t.Setenv(ToolsDirEnv, root)
			t.Cleanup(SetPruneForTest(time.Hour, 0))

			dir := filepath.Join(root, set.Manifest.Hash())
			if name == "preexisting" {
				for _, tool := range set.Manifest.Tools {
					writeEmbeddedCacheFixture(t, filepath.Join(dir, tool.Name), embedtest.Script(tool.Name))
				}
				writeEmbeddedCacheFixture(t, filepath.Join(dir, "bd.ok"), "previous verification")
				writeEmbeddedCacheFixture(t, filepath.Join(dir, UsedStamp), "previous use")
				writeEmbeddedCacheFixture(t, filepath.Join(dir, ".tmp-bd-old"), "partial extraction")
				writeEmbeddedCacheFixture(t, filepath.Join(root, "0123456789abcdef", "bd"), "previous version")
			}
			before := snapshotEmbeddedCache(t, root)

			oldNotice, oldProgress := PrepareNotice, PrepareProgress
			t.Cleanup(func() { PrepareNotice, PrepareProgress = oldNotice, oldProgress })
			PrepareNotice = func() { t.Error("reported an extraction notice for a refused operation") }
			PrepareProgress = func(int, int) { t.Error("reported progress for a refused operation") }
			t.Cleanup(SetExtractWriterForTest(func(w io.Writer) io.Writer {
				t.Error("opened an extraction writer without coordination")
				return w
			}))

			ctx := context.Background()
			tools := []string{"bd", "lambe"}
			PrepareEmbedded(ctx, tools)
			s := embeddedSetNow()
			path, why := s.ensure(ctx, root, set.Manifest.Tools[0])
			if path != "" || !errors.Is(why, errors.ErrUnsupported) {
				t.Errorf("direct cache preparation = %q, %v", path, why)
			}
			s.pruneOld(root)

			for _, tool := range tools {
				if why := s.failed[tool]; !strings.Contains(why, embeddedCoordinationUnavailable) {
					t.Errorf("preparation failure for %s = %q", tool, why)
				}
				if path, why := ResolveEmbeddedCtx(ctx, tool); path != "" || !strings.Contains(why, embeddedCoordinationUnavailable) {
					t.Errorf("resolve %s = %q, %q", tool, path, why)
				}
				found, detail := LocateFound(tool, "", func(string) (string, error) {
					t.Error("built-in refusal triggered a PATH lookup")
					return "", fs.ErrNotExist
				})
				if found.Bin != "" || !strings.Contains(RefusedReason(detail), embeddedCoordinationUnavailable) {
					t.Errorf("locate %s = %+v, %q", tool, found, detail)
				}
				if fix := BuiltInFix(detail); !strings.Contains(fix, "build that supports embedded tool cache coordination") {
					t.Errorf("platform refusal fix = %q", fix)
				}
				path := filepath.Join(dir, tool)
				if got := ResolvedEmbedded(tool); got != "" || IsBuiltInPath(path) || CheckBuiltIn(path) != nil {
					t.Errorf("unprepared tool was registered: %q", got)
				}
			}

			override := filepath.Join(t.TempDir(), "override.exe")
			writeEmbeddedCacheFixture(t, override, "explicit override")
			if found, why := LocateFound("bd", override, nil); found.Bin != override || found.Src != SourceOverride || why != "" {
				t.Errorf("explicit override = %+v, %q", found, why)
			}
			if found, why := LocateFound("rex", "", func(string) (string, error) { return override, nil }); found.Bin != override || found.Src != SourcePATH || why != "" {
				t.Errorf("other tool's PATH lookup = %+v, %q", found, why)
			}

			if after := snapshotEmbeddedCache(t, root); !maps.Equal(before, after) {
				t.Errorf("cache changed: before=%v, after=%v", before, after)
			}
		})
	}
}

func writeEmbeddedCacheFixture(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-30 * 24 * time.Hour)
	for _, p := range []string{path, filepath.Dir(path)} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
}

type embeddedCacheEntry struct {
	mode  fs.FileMode
	mtime int64
	data  string
}

func snapshotEmbeddedCache(t *testing.T, root string) map[string]embeddedCacheEntry {
	t.Helper()
	entries := map[string]embeddedCacheEntry{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if path == root && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		record := embeddedCacheEntry{mode: info.Mode(), mtime: info.ModTime().UnixNano()}
		if !entry.IsDir() {
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			record.data = string(b)
		}
		entries[path] = record
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestPlatformSafeguardEmbeddedLocksRefuse(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	path := filepath.Join(t.TempDir(), "embedded.lock")
	for _, exclusive := range []bool{false, true} {
		file, ok, err := tryFlock(path, exclusive)
		if file != nil || ok || !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("tryFlock(exclusive=%t) = %v, %t, %v", exclusive, file, ok, err)
		}
	}
	if unlock, err := lockWait(ctx, path, time.Second); unlock != nil || !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("lockWait returned unlock=%t, err=%v", unlock != nil, err)
	}
	if err := holdInUse(path, func() error {
		t.Error("ran guarded work without a shared lock")
		return nil
	}); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("holdInUse error = %v", err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("fallback created a lock file: %v", err)
	}
	child, done := interruptContext(ctx)
	defer done()
	cancel()
	if err := child.Err(); !errors.Is(err, context.Canceled) {
		t.Errorf("interruptContext lost the parent's cancellation: %v", err)
	}
}

func TestPlatformSafeguardEmbeddedPreservesManifestErrors(t *testing.T) {
	set := embedtest.Standard()
	t.Cleanup(SetEmbeddedForTest(set.FS))
	if path, why := ResolveEmbedded("unknown"); path != "" || !strings.Contains(why, "does not include unknown") {
		t.Errorf("unknown tool = %q, %q", path, why)
	}
	set.FS["manifest.json"].Data = []byte("{invalid")
	t.Cleanup(SetEmbeddedForTest(set.FS))
	if path, why := ResolveEmbedded("bd"); path != "" || !strings.Contains(why, damagedMark) {
		t.Errorf("damaged manifest = %q, %q", path, why)
	}
}
