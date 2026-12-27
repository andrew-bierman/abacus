package core_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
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
	f, path := filtersAt(t)
	for i := 0; i < core.MaxSavedFilters; i++ {
		if err := f.Save(fmt.Sprintf("f%02d", i), "label:ui"); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.SetStartup("f07", true); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if f.Save("one-too-many", "label:ui") == nil {
		t.Error("a save past the bound must be refused")
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != string(before) {
		t.Fatalf("refused save changed the file: %v", err)
	}
	if err := f.Save("f07", "label:db"); err != nil {
		t.Fatal(err)
	}
	assertSavedStartup(t, f, "f07", "label:db")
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

// A second unreadable file must not replace the backup of the first: it may be the only copy of someone's filters.
func TestSavedFiltersKeepEveryUnreadableFile(t *testing.T) {
	f, p := filtersAt(t)
	for _, raw := range []string{"{first", "{second"} {
		write(t, p, raw)
		if err := f.Save("a", "label:ui"); err != nil {
			t.Fatal(err)
		}
	}
	for path, want := range map[string]string{p + ".corrupt": "{first", p + ".corrupt.1": "{second"} {
		if b, err := os.ReadFile(path); err != nil || string(b) != want {
			t.Errorf("%s = %q, %v; want %q", filepath.Base(path), b, err, want)
		}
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

func assertSavedStartup(t *testing.T, store core.SavedFilters, name, query string) {
	t.Helper()
	got, ok := store.Startup()
	if name == "" {
		if ok {
			t.Fatalf("startup = %+v, want no choice", got)
		}
		return
	}
	if !ok || got.Name != name || got.Query != query || got.Board != store.Board || !got.Startup {
		t.Fatalf("startup = %+v, %t, want %q with %q in Board=%t", got, ok, name, query, store.Board)
	}
}

func TestSavedFiltersStartupPreservesLegacyFavoritesAndDomainChoices(t *testing.T) {
	tasks, path := filtersAt(t)
	board := core.SavedFilters{Path: path, Board: true}
	raw := `{"schema_version":1,"filters":[
		{"name":"z favorite","query":"label:z","pinned":true},
		{"name":"a favorite","query":"label:a","pinned":true},
		{"name":"mine","query":"who:me"},
		{"name":"mine","query":"channel:ui","board":true,"pinned":true}
	]}`
	write(t, path, raw)
	assertSavedStartup(t, tasks, "", "")
	assertSavedStartup(t, board, "", "")
	if after, err := os.ReadFile(path); err != nil || string(after) != raw {
		t.Fatalf("legacy reads changed the file: %v", err)
	}

	for _, change := range []struct {
		store   core.SavedFilters
		name    string
		startup bool
	}{
		{tasks, "mine", true},
		{board, "mine", true},
		{tasks, "z favorite", true},
		{tasks, "mine", false}, // stale selection from the same domain
	} {
		if err := change.store.SetStartup(change.name, change.startup); err != nil {
			t.Fatal(err)
		}
	}
	assertSavedStartup(t, tasks, "z favorite", "label:z")
	assertSavedStartup(t, board, "mine", "channel:ui")
	if got := tasks.List(); len(got) != 3 || got[0].Name != "a favorite" || got[1].Name != "z favorite" || !got[0].Pinned || !got[1].Pinned || got[2].Pinned {
		t.Fatalf("startup changed picker favorites: %+v", got)
	}
	if err := board.Save("mine", "channel:docs"); err != nil {
		t.Fatal(err)
	}
	assertSavedStartup(t, board, "mine", "channel:docs")
	if got, _ := board.Get("mine"); !got.Pinned {
		t.Fatal("same-name replacement dropped the favorite")
	}
	if raw, err := os.ReadFile(path); err != nil || !strings.Contains(string(raw), `"schema_version": 1`) {
		t.Fatalf("startup change did not retain version 1: %s %v", raw, err)
	}
	if err := tasks.SetStartup("z favorite", false); err != nil {
		t.Fatal(err)
	}
	assertSavedStartup(t, tasks, "", "")
	assertSavedStartup(t, board, "mine", "channel:docs")
	if err := board.Delete("mine"); err != nil {
		t.Fatal(err)
	}
	assertSavedStartup(t, board, "", "")
	if got, ok := tasks.Get("mine"); !ok || got.Query != "who:me" {
		t.Fatalf("Board deletion changed a Tasks entry: %+v %t", got, ok)
	}
}

func TestSavedFiltersStartupFallsBackAndCanRepairDuplicateFlags(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"missing file", ""},
		{"malformed JSON", "{not json"},
		{"oversized file", strings.Repeat(" ", 1<<20) + `{"schema_version":1,"filters":[{"name":"one","query":"label:a","startup":true}]}`},
		{"unknown schema", `{"schema_version":2,"filters":[{"name":"one","query":"label:a","startup":true}]}`},
		{"invalid query", `{"schema_version":1,"filters":[{"name":"one","query":"nofield:value","startup":true}]}`},
		{"empty query", `{"schema_version":1,"filters":[{"name":"one","query":"  ","startup":true}]}`},
		{"invalid name", `{"schema_version":1,"filters":[{"name":"-one","query":"label:a","startup":true}]}`},
		{"same name flagged twice", `{"schema_version":1,"filters":[{"name":"one","query":"label:a","startup":true},{"name":"one","query":"label:b","startup":true}]}`},
		{"invalid second flag", `{"schema_version":1,"filters":[{"name":"one","query":"label:a","startup":true},{"name":"-bad","query":"label:b","startup":true}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, path := filtersAt(t)
			if tc.raw != "" {
				write(t, path, tc.raw)
			}
			assertSavedStartup(t, f, "", "")
		})
	}
	tasks, path := filtersAt(t)
	board := core.SavedFilters{Path: path, Board: true}
	write(t, path, `{"schema_version":1,"filters":[
		{"name":"one","query":"label:a","startup":true},
		{"name":"two","query":"label:b","startup":true},
		{"name":"one","query":"channel:a","board":true,"startup":true}
	]}`)
	assertSavedStartup(t, tasks, "", "")
	assertSavedStartup(t, board, "one", "channel:a")
	if err := tasks.SetStartup("one", true); err != nil {
		t.Fatal(err)
	}
	assertSavedStartup(t, tasks, "one", "label:a")
	assertSavedStartup(t, board, "one", "channel:a")
}

func TestSavedFiltersWritesDoNotActivateAmbiguousStartup(t *testing.T) {
	for _, tc := range []struct {
		name            string
		conflictingName string
		board           bool
	}{
		{"duplicate Tasks name", "one", false},
		{"invalid Board name", "-invalid", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, path := filtersAt(t)
			f.Board = tc.board
			other := core.SavedFilters{Path: path, Board: !tc.board}
			write(t, path, fmt.Sprintf(`{"schema_version":1,"filters":[
				{"name":"one","query":"label:a","board":%t,"startup":true},
				{"name":%q,"query":"label:b","board":%t,"startup":true},
				{"name":"other","query":"label:c","board":%t,"startup":true}
			]}`, f.Board, tc.conflictingName, f.Board, other.Board))
			assertSavedStartup(t, f, "", "")
			if err := other.Save("new", "label:d"); err != nil {
				t.Fatal(err)
			}
			assertSavedStartup(t, f, "", "")
			assertSavedStartup(t, other, "other", "label:c")
			if err := f.SetStartup("one", true); err != nil {
				t.Fatal(err)
			}
			assertSavedStartup(t, f, "one", "label:a")
		})
	}
}

func TestSavedFiltersRefusedMutationsLeaveFileUntouched(t *testing.T) {
	for name, raw := range map[string]string{
		"valid":   `{"schema_version":1,"filters":[{"name":"invalid","query":"nofield:value"}]}`,
		"corrupt": "{keep this",
	} {
		t.Run(name, func(t *testing.T) {
			f, path := filtersAt(t)
			write(t, path, raw)
			for _, mutate := range []func() error{
				func() error { return f.SetStartup("missing", true) },
				func() error { return f.SetStartup("missing", false) },
				func() error { return f.SetStartup("invalid", true) },
				func() error { return f.Pin("missing", true) },
				func() error { return f.Delete("missing") },
			} {
				if err := mutate(); err == nil {
					t.Fatal("mutation should have been refused")
				}
				if after, err := os.ReadFile(path); err != nil || string(after) != raw {
					t.Fatalf("refused mutation changed the file: %q %v", after, err)
				}
				if _, err := os.Stat(path + ".corrupt"); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("refused mutation created a recovery file: %v", err)
				}
			}
		})
	}
}
