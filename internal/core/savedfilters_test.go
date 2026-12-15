package core_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/query"
)

func filtersAt(t *testing.T) (core.SavedFilters, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config", "abacus", "saved-filters.json")
	return core.SavedFilters{Path: p}, p
}

func TestSavedFiltersRoundTripSortedPrivateAndReplace(t *testing.T) {
	f, p := filtersAt(t)
	for _, c := range [][2]string{{"ui work", "label:ui"}, {"blocked", "status:blocked"}, {"ui work", "label:ui !status:closed"}} {
		if err := f.Save(c[0], c[1]); err != nil {
			t.Fatal(err)
		}
	}
	got := f.List()
	if len(got) != 2 || got[0].Name != "blocked" || got[1].Name != "ui work" || got[1].Query != "label:ui !status:closed" {
		t.Fatalf("list = %+v (sorted by name, a repeat name replaces)", got)
	}
	if s, ok := f.Get("blocked"); !ok || s.Query != "status:blocked" {
		t.Errorf("get = %+v %v", s, ok)
	}
	if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v %v, want 0600", st, err)
	}
	if err := f.Delete("blocked"); err != nil || len(f.List()) != 1 {
		t.Errorf("delete: %v %v", err, f.List())
	}
	if f.Delete("blocked") == nil {
		t.Error("deleting a missing filter is an error, not silence")
	}
}

func TestSavedFiltersValidation(t *testing.T) {
	f, _ := filtersAt(t)
	for name, c := range map[string][2]string{
		"empty name":        {"", "label:ui"},
		"leading space":     {" a", "label:ui"},
		"control char":      {"a\x1b[2J", "label:ui"},
		"punctuation first": {"-a", "label:ui"},
		"too long name":     {strings.Repeat("n", core.MaxSavedFilterName+1), "label:ui"},
		"empty query":       {"a", "  "},
		"unparseable":       {"a", "nofield:value"},
		"control query":     {"a", "label:ui\x1b"},
		"huge query":        {"a", "label:" + strings.Repeat("x", 3000)},
	} {
		if err := f.Save(c[0], c[1]); err == nil {
			t.Errorf("%s: saved", name)
		}
	}
	if n := len(f.List()); n != 0 {
		t.Errorf("%d filters after refusals", n)
	}
}

func TestSavedFiltersAreBounded(t *testing.T) {
	f, _ := filtersAt(t)
	for i := 0; i < core.MaxSavedFilters; i++ {
		if err := f.Save(fmt.Sprintf("f%02d", i), "label:ui"); err != nil {
			t.Fatal(err)
		}
	}
	if f.Save("one-too-many", "label:ui") == nil {
		t.Error("a save past the bound must be refused")
	}
	if f.Save("f07", "label:db") != nil {
		t.Error("replacing within the bound is fine")
	}
	if len(f.List()) != core.MaxSavedFilters {
		t.Errorf("%d kept", len(f.List()))
	}
}

func TestSavedFiltersCorruptFileIsKeptAside(t *testing.T) {
	f, p := filtersAt(t)
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	if err := os.WriteFile(p, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if len(f.List()) != 0 {
		t.Error("a corrupt file reads as empty")
	}
	if err := f.Save("a", "label:ui"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(p + ".corrupt"); err != nil || string(b) != "{not json" {
		t.Errorf("the unreadable file must be kept: %q %v", b, err)
	}
	if len(f.List()) != 1 {
		t.Error("the save started from empty")
	}
}

func TestSavedFiltersIgnoreHostileStoredEntries(t *testing.T) {
	f, p := filtersAt(t)
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	raw := `{"schema_version":1,"filters":[{"name":"ok","query":"label:ui"},{"name":"bad\u001b[2J","query":"x"},{"name":"ok","query":"dup"},{"name":"ctl","query":"a\u001bb"}]}`
	if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if l := f.List(); len(l) != 1 || l[0].Name != "ok" || l[0].Query != "label:ui" {
		t.Errorf("list = %+v", l)
	}
}

func TestSavedFiltersNeverWriteIntoATrackerDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "proj", ".beads", "state")
	f := core.SavedFilters{Path: filepath.Join(dir, "saved-filters.json")}
	if f.Save("a", "label:ui") == nil {
		t.Error("saved inside .beads")
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("the tracker directory was touched")
	}
	if (core.SavedFilters{Path: "relative.json"}).Save("a", "label:ui") == nil {
		t.Error("a relative path must be refused")
	}
	if (core.SavedFilters{}).Save("a", "label:ui") == nil {
		t.Error("a store with no path keeps nothing, and says so")
	}
}

// Atomic: a save that cannot complete leaves the old file whole. The directory is made read-only,
// so only a write that goes straight to the file (not temp file + rename) could change it.
func TestSavedFiltersWriteIsAtomic(t *testing.T) {
	f, p := filtersAt(t)
	if err := f.Save("keep", "label:ui"); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(p)
	if err := os.Chmod(filepath.Dir(p), 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Dir(p), 0o700)
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	// The lock file already exists, so the lock still works and only the replace can fail.
	if f.Save("new", "label:db") == nil {
		t.Fatal("expected the save to fail in a read-only directory")
	}
	after, _ := os.ReadFile(p)
	if string(before) != string(after) {
		t.Errorf("the file changed although the save failed:\n%s\n---\n%s", before, after)
	}
}

// Readers during a burst of writers always see a whole, parseable file, and concurrent writers
// (here goroutines opening the store independently, as separate abacus processes would) lose nothing.
func TestSavedFiltersConcurrentWritersUnderLockLoseNothing(t *testing.T) {
	f, p := filtersAt(t)
	const n = 20
	var wg sync.WaitGroup
	stop := make(chan struct{})
	bad := make(chan string, 1)
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			if b, err := os.ReadFile(p); err == nil && len(b) > 0 && b[len(b)-1] != '\n' {
				select {
				case bad <- string(b):
				default:
				}
			}
		}
	}()
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			var err error
			for try := 0; try < 100; try++ { // the lock wait is short (500 ms): a busy answer is retried, as a person would
				if err = (core.SavedFilters{Path: p}).Save(fmt.Sprintf("w%02d", i), "label:ui"); !errors.Is(err, core.ErrFiltersBusy) {
					break
				}
			}
			if err != nil {
				t.Errorf("writer %d: %v", i, err)
			}
		}(i)
	}
	wg.Wait()
	close(stop)
	select {
	case b := <-bad:
		t.Fatalf("a reader saw a partial file: %q", b)
	default:
	}
	if got := len(f.List()); got != n {
		t.Errorf("%d of %d concurrent saves survived", got, n)
	}
}

func TestSavedFiltersSeparateBoardNamesAndShareBound(t *testing.T) {
	tasks, path := filtersAt(t)
	board := core.SavedFilters{Path: path, Board: true}
	for _, store := range []core.SavedFilters{tasks, board} {
		if err := store.Save("mine", "who:me"); err != nil {
			t.Fatal(err)
		}
	}
	if err := board.Pin("mine", true); err != nil {
		t.Fatal(err)
	}
	for i := 2; i < core.MaxSavedFilters; i++ {
		if err := board.Save(fmt.Sprintf("f%02d", i), "channel:ui"); err != nil {
			t.Fatal(err)
		}
	}
	if board.Save("extra", "hello") == nil || tasks.Save("extra", "hello") == nil {
		t.Fatal("both domains must respect the shared bound")
	}
	if err := board.Save("mine", "channel:docs"); err != nil {
		t.Fatal(err)
	}
	if sf := board.List()[0]; sf.Name != "mine" || !sf.Pinned || sf.Query != "channel:docs" {
		t.Fatalf("overwrite must preserve pin and sort it first: %+v", sf)
	}
	if sf := tasks.List()[0]; sf.Pinned || sf.Query != "who:me" {
		t.Fatalf("Board touched Tasks filter: %+v", sf)
	}
	if err := board.Delete("mine"); err != nil || board.Pin("mine", true) == nil || len(tasks.List()) != 1 {
		t.Fatalf("domain-specific delete failed: %v", err)
	}
}

func writeFilterFixture(t *testing.T, path, fixture string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSavedFiltersVersionOneFixtures(t *testing.T) {
	const before304 = `{"schema_version":1,"filters":[{"name":"mine","query":"who:me","pinned":true}]}`
	const after304 = `{"schema_version":1,"filters":[{"name":"mine","query":"who:me","pinned":true},{"name":"mine","query":"channel:ui","board":true,"pinned":true}]}`
	for _, tc := range []struct {
		name, fixture string
		board         bool
	}{
		{"pre-304", before304, false},
		{"304", after304, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tasks, path := filtersAt(t)
			board := core.SavedFilters{Path: path, Board: true}
			kanban := core.SavedFilters{Path: path, Kanban: true}
			writeFilterFixture(t, path, tc.fixture)
			if len(kanban.List()) != 0 {
				t.Fatal("legacy Tasks filters must stay in List")
			}
			for _, store := range []core.SavedFilters{tasks, kanban, board} {
				if sf, ok := store.Default(); ok {
					t.Fatalf("legacy favorite became a startup default: %+v", sf)
				}
			}
			if err := kanban.Save("mine", "label:ui"); err != nil {
				t.Fatal(err)
			}
			if err := kanban.ToggleDefault("mine"); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var old struct {
				Version int                `json:"schema_version"`
				Filters []core.SavedFilter `json:"filters"`
			}
			if err := json.Unmarshal(data, &old); err != nil {
				t.Fatal(err)
			}
			want := []core.SavedFilter{{Name: "mine", Query: "who:me", Pinned: true}}
			if tc.board {
				want = append(want, core.SavedFilter{Name: "mine", Query: "channel:ui", Board: true, Pinned: true})
			}
			if old.Version != 1 || !slices.Equal(old.Filters, want) {
				t.Fatalf("legacy reader sees version %d and %+v, want version 1 and %+v", old.Version, old.Filters, want)
			}
		})
	}
}

func TestSavedFiltersScopedStartupDefaults(t *testing.T) {
	tasks, path := filtersAt(t)
	kanban := core.SavedFilters{Path: path, Kanban: true}
	board := core.SavedFilters{Path: path, Board: true}
	save := func(store core.SavedFilters, name, q string) {
		t.Helper()
		if err := store.Save(name, q); err != nil {
			t.Fatal(err)
		}
	}
	toggle := func(store core.SavedFilters, name string) {
		t.Helper()
		if err := store.ToggleDefault(name); err != nil {
			t.Fatal(err)
		}
	}
	check := func(store core.SavedFilters, name, q string) {
		t.Helper()
		sf, ok := store.Default()
		if ok != (name != "") || sf.Name != name || sf.Query != q {
			t.Fatalf("Default() = %+v, %t; want %q, %q", sf, ok, name, q)
		}
	}
	save(tasks, "mine", "who:me")
	save(kanban, "mine", "label:ui")
	save(kanban, "another", "status:open")
	save(board, "mine", "channel:ui")
	if err := tasks.ToggleDefault("mine"); err == nil {
		t.Fatal("Tasks List should reject startup defaults")
	}
	toggle(kanban, "mine")
	toggle(board, "mine")
	check(kanban, "mine", "label:ui")
	check(board, "mine", "channel:ui")
	toggle(kanban, "another")
	save(kanban, "another", "status:blocked")
	check(kanban, "another", "status:blocked")
	toggle(kanban, "another")
	check(kanban, "", "")
	if _, ok := kanban.Get("another"); !ok {
		t.Fatal("clearing the default removed its entry")
	}
	toggle(kanban, "mine")
	if err := board.Delete("mine"); err != nil {
		t.Fatal(err)
	}
	save(board, "mine", "channel:docs")
	check(board, "", "")
	check(kanban, "mine", "label:ui")
	if sf, ok := tasks.Get("mine"); !ok || sf.Query != "who:me" {
		t.Fatalf("List entry changed: %+v, %t", sf, ok)
	}
}

func TestSavedFiltersIgnoreUnusableStartupDefaults(t *testing.T) {
	for _, tc := range []struct {
		name, pin, query string
	}{
		{"missing", `"missing"`, "label:ui"},
		{"malformed", `{"name":"mine"}`, "label:ui"},
		{"too long", fmt.Sprintf("%q", strings.Repeat("x", core.MaxSavedFilterName+1)), "label:ui"},
		{"empty query", `"mine"`, "  "},
		{"invalid query", `"mine"`, "nofield:value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, path := filtersAt(t)
			kanban := core.SavedFilters{Path: path, Kanban: true}
			board := core.SavedFilters{Path: path, Board: true}
			fixture := fmt.Sprintf(`{"schema_version":1,"filters":[{"name":"mine","board":true,"query":"author:me"}],"kanban_filters":[{"name":"mine","query":%q}],"pins":{"kanban":%s,"board":"mine"}}`, tc.query, tc.pin)
			writeFilterFixture(t, path, fixture)
			if sf, ok := kanban.Default(); ok {
				t.Fatalf("unusable default resolved: %+v", sf)
			}
			if sf, ok := board.Default(); !ok || sf.Query != "author:me" {
				t.Fatalf("invalid Kanban default affected Board: %+v, %t", sf, ok)
			}
			if err := kanban.ToggleDefault("absent"); err == nil {
				t.Fatal("set a default for an absent entry")
			}
			if tc.name == "missing" {
				if err := kanban.Save("missing", "status:open"); err != nil {
					t.Fatal(err)
				}
				if sf, ok := kanban.Default(); ok {
					t.Fatalf("saving a name revived its stale default: %+v", sf)
				}
				if err := kanban.ToggleDefault("missing"); err != nil {
					t.Fatal(err)
				}
				if sf, ok := kanban.Default(); !ok || sf.Name != "missing" {
					t.Fatalf("explicit default = %+v, %t", sf, ok)
				}
			}
			if tc.name == "empty query" || tc.name == "invalid query" {
				if err := kanban.Save("valid", "label:ui"); err != nil {
					t.Fatal(err)
				}
				if err := kanban.ToggleDefault("valid"); err != nil {
					t.Fatal(err)
				}
				if err := kanban.ToggleDefault("mine"); err == nil {
					t.Fatal("set a default for an unusable entry")
				}
			}
		})
	}
}

func TestSavedFiltersSharedCapacityPreservesDefaults(t *testing.T) {
	tasks, path := filtersAt(t)
	kanban := core.SavedFilters{Path: path, Kanban: true}
	board := core.SavedFilters{Path: path, Board: true}
	stores := []core.SavedFilters{tasks, kanban, board}
	for i := 0; i < core.MaxSavedFilters; i++ {
		if err := stores[i%len(stores)].Save(fmt.Sprintf("filter%02d", i), strings.Repeat("<", query.MaxLen)); err != nil {
			t.Fatal(err)
		}
	}
	if err := kanban.ToggleDefault("filter01"); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) > 1<<20 {
		t.Fatalf("file exceeds the encoding bound: %d bytes", len(before))
	}
	for _, store := range stores {
		if err := store.Save("extra", "label:ui"); err == nil {
			t.Fatal("accepted an extra entry at capacity")
		}
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("rejected saves changed the stored file: %v", err)
	}
	if err := kanban.Save("filter01", "label:ui"); err != nil {
		t.Fatal(err)
	}
	if sf, ok := kanban.Default(); !ok || sf.Query != "label:ui" {
		t.Fatalf("replacement lost the default: %+v, %t", sf, ok)
	}
}

func TestSavedFiltersRejectedCorruptRecoveryPreservesOriginal(t *testing.T) {
	for _, tc := range []struct {
		name, fixture string
	}{
		{"malformed", "{not json"},
		{"oversized", `{"schema_version":1,"filters":[{"name":"old","query":"label:ui"}]}` + strings.Repeat(" ", 1<<20)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, path := filtersAt(t)
			store := core.SavedFilters{Path: path, Kanban: true}
			writeFilterFixture(t, path, tc.fixture)
			if err := store.ToggleDefault("old"); err == nil {
				t.Fatal("accepted a default from an unusable file")
			}
			if b, err := os.ReadFile(path); err != nil || string(b) != tc.fixture {
				t.Fatalf("rejected mutation changed the original: %v", err)
			}
			if _, err := os.Stat(path + ".corrupt"); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("rejected mutation created a backup: %v", err)
			}
			if err := store.Save("new", "label:ui"); err != nil {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(path + ".corrupt"); err != nil || string(b) != tc.fixture {
				t.Fatalf("recovery lost the original: %v", err)
			}
			if info, err := os.Stat(path + ".corrupt"); err != nil || info.Mode().Perm() != 0o600 {
				t.Fatalf("recovery backup is not private: %v, %v", info, err)
			}
		})
	}
}

func TestSavedFiltersConcurrentTogglesUseCurrentState(t *testing.T) {
	_, path := filtersAt(t)
	kanban := core.SavedFilters{Path: path, Kanban: true}
	board := core.SavedFilters{Path: path, Board: true}
	for _, store := range []core.SavedFilters{kanban, board} {
		if err := store.Save("mine", "who:me"); err != nil {
			t.Fatal(err)
		}
	}
	mutations := []func() error{
		func() error { return kanban.ToggleDefault("mine") },
		func() error { return kanban.ToggleDefault("mine") },
		func() error { return kanban.TogglePin("mine") },
		func() error { return kanban.TogglePin("mine") },
		func() error { return board.ToggleDefault("mine") },
	}
	var wg sync.WaitGroup
	for _, mutate := range mutations {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := mutate(); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if _, ok := kanban.Default(); ok {
		t.Error("two Kanban default toggles should leave it unset")
	}
	if sf, _ := kanban.Get("mine"); sf.Pinned {
		t.Error("two Kanban favorite toggles should leave it unset")
	}
	if _, ok := board.Default(); !ok {
		t.Error("Board default was lost")
	}
}
