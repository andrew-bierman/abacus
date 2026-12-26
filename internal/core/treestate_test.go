package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func newState(t *testing.T) (*TreeState, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "state", "tasks-tree.json")
	return NewTreeState(p), p
}

func TestTreeStateRoundTripPerTracker(t *testing.T) {
	s, p := newState(t)
	if got := s.Load("/trk/a"); len(got.Folded) != 0 || got.View != "" {
		t.Fatalf("nothing saved yet: %+v", got)
	}
	if err := s.Save("/trk/a", TreeLayout{Folded: []string{"ac-9", "ac-1", "ac-9"}, View: "flat"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Save("/trk/b", TreeLayout{Folded: []string{"x-1"}}); err != nil {
		t.Fatal(err)
	}
	a, b := s.Load("/trk/a"), s.Load("/trk/b")
	if !slices.Equal(a.Folded, []string{"ac-1", "ac-9"}) || a.View != "flat" {
		t.Errorf("a: %+v (sorted, deduplicated)", a)
	}
	if !slices.Equal(b.Folded, []string{"x-1"}) || b.View != "" {
		t.Errorf("b: %+v (another tracker's choices must not leak)", b)
	}
	// A new store over the same file sees it: the state survives the process.
	if got := NewTreeState(p).Load("/trk/a"); !slices.Equal(got.Folded, a.Folded) {
		t.Errorf("reload: %+v", got)
	}
	st, err := os.Stat(p)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("state file mode: %v %v", st, err)
	}
}

func TestTreeStateIsAbacusStateNotTheTracker(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	p, err := DefaultTreeStatePath()
	if err != nil || p != filepath.Join(dir, "abacus", "tasks-tree.json") {
		t.Fatalf("path %q err %v", p, err)
	}
	t.Setenv("XDG_STATE_HOME", "relative/dir")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("ABACUS_HOME", "")
	t.Setenv("HOME", dir)
	if p, _ := DefaultTreeStatePath(); !filepath.IsAbs(p) || filepath.Dir(p) != filepath.Join(dir, ".abacus", "state") {
		t.Errorf("a relative XDG_STATE_HOME is ignored: %q", p)
	}
}

func TestTreeStateSavingEmptyClearsTheTracker(t *testing.T) {
	s, p := newState(t)
	_ = s.Save("/t", TreeLayout{Folded: []string{"a"}, View: "tree"})
	_ = s.Save("/t", TreeLayout{})
	b, _ := os.ReadFile(p)
	var f struct {
		Trackers map[string]json.RawMessage `json:"trackers"`
	}
	_ = json.Unmarshal(b, &f)
	if _, ok := f.Trackers["/t"]; ok {
		t.Errorf("an empty layout is the default, not an entry: %s", b)
	}
}

func TestTreeStateBadFilesAreEmptyAndOverwritable(t *testing.T) {
	for name, body := range map[string]string{
		"garbage":       "\x00\x01 not json",
		"wrong version": `{"schema_version":2,"trackers":{"/t":{"folded":["a"]}}}`,
		"wrong types":   `{"schema_version":1,"trackers":{"/t":{"folded":"a","view":7}}}`,
		"empty":         ``,
		"array":         `[1,2]`,
	} {
		s, p := newState(t)
		_ = os.MkdirAll(filepath.Dir(p), 0o700)
		_ = os.WriteFile(p, []byte(body), 0o600)
		if got := s.Load("/t"); len(got.Folded) != 0 || got.View != "" {
			t.Errorf("%s: loaded %+v", name, got)
		}
		if err := s.Save("/t", TreeLayout{Folded: []string{"a"}}); err != nil {
			t.Errorf("%s: save over a bad file: %v", name, err)
		}
		if got := s.Load("/t"); !slices.Equal(got.Folded, []string{"a"}) {
			t.Errorf("%s: after save %+v", name, got)
		}
	}
}

func TestTreeStateHostileAndBounded(t *testing.T) {
	s, p := newState(t)
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	hostile := map[string]any{"schema_version": 1, "trackers": map[string]any{"/t": map[string]any{"folded": []string{"ok", "bad\x1b[2Jid", "", strings.Repeat("a", 500)}, "view": "<script>"}}}
	b, _ := json.Marshal(hostile)
	_ = os.WriteFile(p, b, 0o600)
	got := s.Load("/t")
	if !slices.Equal(got.Folded, []string{"ok", "bad[2Jid"}) {
		t.Errorf("ids are sanitized, empty and oversize ones dropped: %q", got.Folded)
	}
	if got.View != "" {
		t.Errorf("an unknown view is the default: %q", got.View)
	}
	var many []string
	for i := 0; i < maxFolded+50; i++ {
		many = append(many, fmt.Sprintf("id-%05d", i))
	}
	if err := s.Save("/big", TreeLayout{Folded: many}); err != nil {
		t.Fatal(err)
	}
	if n := len(s.Load("/big").Folded); n != maxFolded {
		t.Errorf("folded ids per tracker are capped: %d", n)
	}
	big := make([]byte, maxStateFile+10)
	_ = os.WriteFile(p, big, 0o600)
	if got := s.Load("/big"); len(got.Folded) != 0 {
		t.Errorf("an oversized file is not read: %d", len(got.Folded))
	}
}

func TestTreeStateKeepsTheNewestTrackers(t *testing.T) {
	s, _ := newState(t)
	clock := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { clock = clock.Add(time.Minute); return clock }
	for i := 0; i < maxTrackers+5; i++ {
		_ = s.Save(fmt.Sprintf("/t%02d", i), TreeLayout{Folded: []string{"a"}})
	}
	if got := s.Load("/t00"); len(got.Folded) != 0 {
		t.Error("the oldest tracker was dropped")
	}
	if got := s.Load(fmt.Sprintf("/t%02d", maxTrackers+4)); len(got.Folded) != 1 {
		t.Error("the newest tracker was kept")
	}
}

func TestTreeStateNilAndRelativeAreSafe(t *testing.T) {
	var s *TreeState
	if got := s.Load("/t"); len(got.Folded) != 0 {
		t.Error("nil store loads nothing")
	}
	if err := s.Save("/t", TreeLayout{Folded: []string{"a"}}); err != nil {
		t.Errorf("nil store: saving is a no-op, got %v", err)
	}
	if err := NewTreeState("rel/path.json").Save("/t", TreeLayout{Folded: []string{"a"}}); err == nil {
		t.Error("a relative path is refused, never written under the working directory")
	}
}

func TestTreeStateDropsLegacyNameKeysOnSave(t *testing.T) {
	s, p := newState(t)
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	_ = os.WriteFile(p, []byte(`{"schema_version":1,"trackers":{"name:api":{"folded":["a"]},"/abs/api":{"folded":["b"]}}}`), 0o600)
	if err := s.Save("/other", TreeLayout{Folded: []string{"c"}}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if strings.Contains(string(b), "name:api") || !strings.Contains(string(b), "/abs/api") {
		t.Errorf("legacy basename keys (ambiguous between projects) go on the first save, rooted ones stay: %s", b)
	}
}

func TestTreeStateConcurrentWritersLoseNothing(t *testing.T) {
	_, p := newState(t)
	const n = 20
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			st := NewTreeState(p)
			st.lockWait = 30 * time.Second // a loaded machine must not turn contention into a failure
			errs <- st.Save(fmt.Sprintf("/trk/%02d", i), TreeLayout{Folded: []string{fmt.Sprintf("id-%02d", i)}})
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("a writer failed: %v", err)
		}
	}
	st := NewTreeState(p)
	for i := 0; i < n; i++ {
		if got := st.Load(fmt.Sprintf("/trk/%02d", i)).Folded; !slices.Equal(got, []string{fmt.Sprintf("id-%02d", i)}) {
			t.Errorf("writer %d lost its update: %v", i, got)
		}
	}
}

func TestTreeStateSaveGivesUpWhenAnotherHoldsTheLock(t *testing.T) {
	s, p := newState(t)
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	unlock, err := lockTree(p+".lock", time.Second)
	if err != nil {
		t.Skipf("no file locks here: %v", err)
	}
	defer unlock()
	s.lockWait = 60 * time.Millisecond
	start := time.Now()
	if err := s.Save("/t", TreeLayout{Folded: []string{"a"}}); err == nil {
		t.Fatal("a held lock must not be overwritten through")
	}
	if time.Since(start) > 2*time.Second {
		t.Error("the wait is bounded")
	}
}

// A state file linked somewhere else (a dotfiles repository) is written through the link.
func TestTreeStateSaveKeepsASymlinkedFile(t *testing.T) {
	d := t.TempDir()
	target, link := filepath.Join(d, "dotfiles.json"), filepath.Join(d, "tasks-tree.json")
	if err := os.WriteFile(target, []byte(`{"schema_version":1,"trackers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skip("no symlinks:", err)
	}
	if err := NewTreeState(link).Save("/x", TreeLayout{View: "flat"}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(link)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link was replaced: %v %v", fi, err)
	}
	if b, _ := os.ReadFile(target); !strings.Contains(string(b), `"/x"`) {
		t.Fatalf("the target was not written: %s", b)
	}
}
