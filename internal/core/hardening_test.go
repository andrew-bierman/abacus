package core

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// hardUnreadable makes path unreadable (mode 000) for the rest of the test and returns its bytes.
// It skips where that cannot be staged: Windows, and root, which reads through any mode.
func hardUnreadable(t *testing.T, path string) []byte {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a file the process cannot read")
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	return before
}

// hardUnchanged checks a refused write left path's bytes, and nothing beside it but lock files.
func hardUnchanged(t *testing.T, path string, before []byte) {
	t.Helper()
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("an unreadable file was replaced:\nbefore %s\nafter  %s", before, after)
	}
	ents, _ := os.ReadDir(filepath.Dir(path))
	for _, e := range ents {
		if n := e.Name(); n != filepath.Base(path) && !strings.HasSuffix(n, ".lock") {
			t.Errorf("a refused write left %s behind", n)
		}
	}
}

func hardTracker(t *testing.T) string {
	t.Helper()
	d := filepath.Join(t.TempDir(), "proj")
	if err := os.MkdirAll(filepath.Join(d, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, ".beads", "metadata.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	return d
}

func hardSymlink(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func hardIsSymlink(t *testing.T, path string) bool {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode()&os.ModeSymlink != 0
}

// An unreadable saved-filters file is not a missing one: a save must not replace it.
func TestHardeningSavedFiltersNeverReplaceAnUnreadableFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cfg", "saved-filters.json")
	f := SavedFilters{Path: p}
	if err := f.Save("keep", "label:ui"); err != nil {
		t.Fatal(err)
	}
	before := hardUnreadable(t, p)
	if err := f.Save("new", "status:open"); err == nil || !strings.Contains(err.Error(), "saved filters:") {
		t.Errorf("save over an unreadable file: %v", err)
	}
	if err := f.Delete("keep"); err == nil {
		t.Error("delete with an unreadable file reported success")
	}
	if got := f.List(); len(got) != 0 {
		t.Errorf("a reader shows nothing: %+v", got)
	}
	hardUnchanged(t, p, before)
	if _, ok := f.Get("keep"); !ok {
		t.Error("the original filter is gone")
	}
}

// A corrupt saved-filters file is still set aside and replaced, as documented.
func TestHardeningSavedFiltersStillSetACorruptFileAside(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cfg", "saved-filters.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := SavedFilters{Path: p}
	if err := f.Save("new", "status:open"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(p + ".corrupt"); err != nil || string(b) != "not json" {
		t.Errorf("corrupt file not kept: %q %v", b, err)
	}
	if _, ok := f.Get("new"); !ok {
		t.Error("the new filter was not saved")
	}
}

func TestHardeningSearchHistoryNeverReplacesAnUnreadableFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state", "search-history.json")
	h := SearchHistory{Path: p}
	if err := h.Add(HistoryGlobal, "keep"); err != nil {
		t.Fatal(err)
	}
	before := hardUnreadable(t, p)
	if err := h.Add(HistoryGlobal, "new"); err == nil || !strings.Contains(err.Error(), "search history:") {
		t.Errorf("add over an unreadable file: %v", err)
	}
	if got := h.Load(HistoryGlobal); len(got) != 0 {
		t.Errorf("a reader shows nothing: %q", got)
	}
	hardUnchanged(t, p, before)
	if got := h.Load(HistoryGlobal); !slices.Equal(got, []string{"keep"}) {
		t.Errorf("history = %q", got)
	}
}

func TestHardeningRecentTrackersNeverReplaceAnUnreadableFile(t *testing.T) {
	a, b := hardTracker(t), hardTracker(t)
	p := filepath.Join(t.TempDir(), "state", "recent-trackers.json")
	r := RecentTrackers{Path: p}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := r.Touch(a, now); err != nil {
		t.Fatal(err)
	}
	before := hardUnreadable(t, p)
	if err := r.Touch(b, now.Add(time.Minute)); err == nil || !strings.Contains(err.Error(), "recent trackers:") {
		t.Errorf("touch over an unreadable file: %v", err)
	}
	if got := r.List(); len(got) != 0 {
		t.Errorf("a reader shows nothing: %+v", got)
	}
	hardUnchanged(t, p, before)
	if got := r.List(); len(got) != 1 || got[0].Dir != a {
		t.Errorf("list = %+v", got)
	}
}

func TestHardeningTreeStateNeverReplacesAnUnreadableFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state", "tasks-tree.json")
	s := NewTreeState(p)
	if err := s.Save("/keep", TreeLayout{Folded: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	before := hardUnreadable(t, p)
	if err := s.Save("/new", TreeLayout{Folded: []string{"b"}}); err == nil || !strings.Contains(err.Error(), "tree state:") {
		t.Errorf("save over an unreadable file: %v", err)
	}
	if got := s.Load("/keep"); !got.empty() {
		t.Errorf("a reader shows nothing: %+v", got)
	}
	hardUnchanged(t, p, before)
	if got := s.Load("/keep"); !slices.Equal(got.Folded, []string{"a"}) {
		t.Errorf("layout = %+v", got)
	}
}

func hardConfig(t *testing.T, body string) (ConfigStore, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "abacus", "config.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if body != "" {
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return ConfigStore{Path: p}, p
}

// A key this build does not know (a newer abacus wrote it) survives a rewrite, at any level, and the
// keys this build does know still follow the typed config: set, changed and removed.
func TestHardeningConfigRewriteKeepsKeysThisBuildDoesNotKnow(t *testing.T) {
	st, p := hardConfig(t, `{"actor":"a","future_key":"v","ui":{"future":1}}`)
	if err := st.Update(func(c *Config) error { return c.Set("actor", "b") }); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	want := "{\n  \"actor\": \"b\",\n  \"ui\": {\n    \"future\": 1\n  },\n  \"future_key\": \"v\"\n}\n"
	if string(b) != want {
		t.Errorf("file =\n%s\nwant\n%s", b, want)
	}

	st, p = hardConfig(t, `{
  // a note
  "Actor": "a",
  "board_url": "http://127.0.0.1:1",
  "zeta": {"deep": [1, {"x": null}], "s": "<&>"},
  "alpha": [ 1,   2 ],
  "roots": ["/gone"],
  "ui": {"hidden_tabs": ["tasks"], "columns": {"tasks": ["age"]}, "later": {"k": true}}
}`)
	note, err := st.UpdateNote(func(c *Config) error {
		c.Roots = nil // a known key this change removes
		c.BoardURL = ""
		c.UI.HiddenTabs = nil
		return c.Set("actor", "b")
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(note, "comment") {
		t.Errorf("note = %q", note)
	}
	b, _ = os.ReadFile(p)
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	wantMap := map[string]any{
		"actor": "b",
		"zeta":  map[string]any{"deep": []any{1.0, map[string]any{"x": nil}}, "s": "<&>"},
		"alpha": []any{1.0, 2.0},
		"ui":    map[string]any{"columns": map[string]any{"tasks": []any{"age"}}, "later": map[string]any{"k": true}},
	}
	wb, _ := json.Marshal(wantMap)
	gb, _ := json.Marshal(got)
	if !bytes.Equal(wb, gb) {
		t.Errorf("file = %s\nwant   %s", gb, wb)
	}
	if strings.Contains(string(b), "Actor") {
		t.Errorf("a known key in another case was carried as unknown:\n%s", b)
	}
	if c, err := st.Load(); err != nil || c.Actor != "b" || len(c.Roots) != 0 || c.BoardURL != "" {
		t.Errorf("load = %+v %v", c, err)
	}
	// A second rewrite is stable, and removing the last known ui key keeps the unknown one.
	if err := st.Update(func(c *Config) error { c.UI.Columns = nil; return nil }); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(p)
	want = "{\n  \"actor\": \"b\",\n  \"ui\": {\n    \"later\": {\n      \"k\": true\n    }\n  },\n  \"alpha\": [\n    1,\n    2\n  ],\n  \"zeta\": {\n    \"deep\": [\n      1,\n      {\n        \"x\": null\n      }\n    ],\n    \"s\": \"<&>\"\n  }\n}\n"
	if string(b) != want {
		t.Errorf("file =\n%s\nwant\n%s", b, want)
	}
}

// With nothing unknown in the file the output is exactly the typed config's JSON, as before.
func TestHardeningConfigRewriteWithoutUnknownKeysIsTheTypedJSON(t *testing.T) {
	st, p := hardConfig(t, `{"actor":"a","roots":["/r"],"ui":{"hidden_tabs":["tasks"]}}`)
	if err := st.Update(func(c *Config) error { return c.Set("actor", "b") }); err != nil {
		t.Fatal(err)
	}
	c, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.MarshalIndent(c, "", "  ")
	if b, _ := os.ReadFile(p); string(b) != string(want)+"\n" {
		t.Errorf("file =\n%s\nwant\n%s", b, want)
	}
}

// A config.json that is a symlink (into a dotfiles repository) stays a symlink: the file it points
// at is the one replaced.
func TestHardeningConfigUpdateWritesThroughASymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "dotfiles", "abacus.json")
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(`{"actor":"a"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "config", "abacus", "config.json")
	hardSymlink(t, filepath.Join("..", "..", "dotfiles", "abacus.json"), link) // relative, as dotfile managers make them
	st := ConfigStore{Path: link}
	if err := st.Update(func(c *Config) error { return c.Set("actor", "b") }); err != nil {
		t.Fatal(err)
	}
	if !hardIsSymlink(t, link) {
		t.Error("the symlink was replaced by a regular file")
	}
	if b, _ := os.ReadFile(target); !strings.Contains(string(b), `"actor": "b"`) {
		t.Errorf("the link's target was not updated: %s", b)
	}
	if c, err := st.Load(); err != nil || c.Actor != "b" {
		t.Errorf("load through the link = %+v %v", c, err)
	}
	ents, _ := os.ReadDir(filepath.Dir(target))
	for _, e := range ents {
		if strings.Contains(e.Name(), ".tmp") {
			t.Errorf("temp file left beside the target: %s", e.Name())
		}
	}
}

// A dangling link is written through when its directory exists (the target is created), and is an
// error that leaves the link alone when it does not.
func TestHardeningConfigUpdateWithADanglingSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "dotfiles", "abacus.json")
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "config", "abacus", "config.json")
	hardSymlink(t, target, link)
	st := ConfigStore{Path: link}
	if c, err := st.Load(); err != nil || c.Actor != "" {
		t.Fatalf("a dangling link loads as empty: %+v %v", c, err)
	}
	if err := st.Update(func(c *Config) error { return c.Set("actor", "b") }); err != nil {
		t.Fatal(err)
	}
	if !hardIsSymlink(t, link) {
		t.Error("the symlink was replaced by a regular file")
	}
	if b, _ := os.ReadFile(target); !strings.Contains(string(b), `"actor": "b"`) {
		t.Errorf("the link's target was not created: %s", b)
	}

	nowhere := filepath.Join(root, "config", "other", "config.json")
	hardSymlink(t, filepath.Join(root, "missing-dir", "abacus.json"), nowhere)
	if err := (ConfigStore{Path: nowhere}).Update(func(c *Config) error { return c.Set("actor", "b") }); err == nil {
		t.Error("a link into a missing directory reported success")
	}
	if !hardIsSymlink(t, nowhere) {
		t.Error("a failed update replaced the symlink")
	}
	if _, err := os.Stat(filepath.Join(root, "missing-dir")); !os.IsNotExist(err) {
		t.Errorf("the missing directory was created: %v", err)
	}
}

// A project file comes with a repository, so a link there is never followed to a file elsewhere.
func TestHardeningProjectConfigUpdateNeverFollowsASymlink(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(root, "outside.json")
	if err := os.WriteFile(outside, []byte(`{"actor":"a"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "proj", ProjectConfigDir, "config.json")
	hardSymlink(t, outside, link)
	if err := (ConfigStore{Path: link}).Update(func(c *Config) error { return c.Set("actor", "b") }); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(outside); string(b) != `{"actor":"a"}` {
		t.Errorf("a file outside the project was written through its link: %s", b)
	}
	if hardIsSymlink(t, link) {
		t.Error("the project file is still a link")
	}
}

// The state files written by writeJSONAtomic keep a symlink too, and never follow one into a tracker.
func TestHardeningStateWritesGoThroughASymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "dotfiles", "filters.json")
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(`{"schema_version":1,"filters":[{"name":"keep","query":"label:ui"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "config", "saved-filters.json")
	hardSymlink(t, target, link)
	f := SavedFilters{Path: link}
	if err := f.Save("new", "status:open"); err != nil {
		t.Fatal(err)
	}
	if !hardIsSymlink(t, link) {
		t.Error("the symlink was replaced by a regular file")
	}
	if b, _ := os.ReadFile(target); !strings.Contains(string(b), `"new"`) || !strings.Contains(string(b), `"keep"`) {
		t.Errorf("the link's target was not updated: %s", b)
	}

	beads := filepath.Join(root, "proj", ".beads")
	if err := os.MkdirAll(beads, 0o700); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(root, "state", "search-history.json")
	hardSymlink(t, filepath.Join(beads, "history.json"), dangling)
	if err := (SearchHistory{Path: dangling}).Add(HistoryGlobal, "q"); err == nil || !strings.Contains(err.Error(), "tracker directory") {
		t.Errorf("a dangling link into .beads: %v", err)
	}
	if ents, _ := os.ReadDir(beads); len(ents) != 0 {
		t.Errorf("something was written into .beads: %v", ents)
	}
}

// A save that was killed leaves its temp file behind; Prune removes it once it is old, and leaves a
// fresh one (a save in flight) and the real snapshots alone.
func TestHardeningPruneRemovesStaleTempFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "workspace-cache")
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	s := DiskSnapshotStore{Dir: dir, Version: "v", Now: func() time.Time { return now }}
	s.Save("/ws/a", "fp", TaskSnapshot{})
	snap := s.path("/ws/a")
	if _, err := os.Stat(snap); err != nil {
		t.Fatal(err)
	}
	// The name writeAtomic really uses, taken from a live temp file rather than assumed.
	probe, err := os.CreateTemp(dir, ".tmp-")
	if err != nil {
		t.Fatal(err)
	}
	probe.Close()
	if !strings.HasPrefix(filepath.Base(probe.Name()), ".tmp-") {
		t.Fatalf("temp name %s", probe.Name())
	}
	old, fresh, other := probe.Name(), filepath.Join(dir, ".tmp-222"), filepath.Join(dir, "notes.txt")
	sub := filepath.Join(dir, ".tmp-dir")
	for _, p := range []string{fresh, other} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for p, age := range map[string]time.Duration{old: 2 * time.Hour, fresh: 10 * time.Minute, other: 48 * time.Hour, sub: 48 * time.Hour, snap: 48 * time.Hour} {
		if err := os.Chtimes(p, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	s.Prune([]string{"/ws/a"})
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("a stale temp file was kept: %v", err)
	}
	for _, p := range []string{fresh, other, sub, snap} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s was removed: %v", filepath.Base(p), err)
		}
	}
}

// A corrupt saved-filters file behind a symlink is set aside beside the real file; the link stays a link.
func TestHardeningCorruptSavedFiltersBehindASymlinkKeepTheLink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "dotfiles", "filters.json")
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(`{not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "config", "saved-filters.json")
	hardSymlink(t, target, link)
	if err := (SavedFilters{Path: link}).Save("new", "status:open"); err != nil {
		t.Fatal(err)
	}
	if !hardIsSymlink(t, link) {
		t.Error("the symlink was replaced")
	}
	if b, _ := os.ReadFile(target); !strings.Contains(string(b), `"new"`) {
		t.Errorf("the link's target was not rewritten: %s", b)
	}
	if b, _ := os.ReadFile(target + ".corrupt"); string(b) != `{not json` {
		t.Errorf("the corrupt bytes were not kept beside the target: %q", b)
	}
}
