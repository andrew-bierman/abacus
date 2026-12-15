package core_test

import (
	"encoding/json"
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
	writeFiltersFixture(t, p, "{not json")
	if len(f.List()) != 0 {
		t.Error("a corrupt file reads as empty")
	}
	if err := f.Delete("missing"); err == nil {
		t.Fatal("deletion should be refused")
	}
	if b, err := os.ReadFile(p); err != nil || string(b) != "{not json" {
		t.Fatalf("a rejected update changed the unreadable file: %q %v", b, err)
	}
	if err := f.Save("a", "label:ui"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(p + ".corrupt"); err != nil || string(b) != "{not json" {
		t.Errorf("the unreadable file must be kept: %q %v", b, err)
	}
	if st, err := os.Stat(p + ".corrupt"); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("backup mode %v %v, want 0600", st, err)
	}
	if len(f.List()) != 1 {
		t.Error("the save started from empty")
	}
}

func TestSavedFiltersBoundFileReads(t *testing.T) {
	f, p := filtersAt(t)
	raw := `{"schema_version":1,"filters":[{"name":"default","query":"status:open"}]}` +
		strings.Repeat(" ", 1<<20)
	writeFiltersFixture(t, p, raw)
	if got := f.List(); len(got) != 0 {
		t.Fatalf("read entries from an oversized file: %+v", got)
	}
	if err := f.Save("new", "status:blocked"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(p + ".corrupt"); err != nil || string(b) != raw {
		t.Fatalf("oversized backup: read %d bytes, want %d: %v", len(b), len(raw), err)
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
	tasks, p := filtersAt(t)
	board := core.SavedFilters{Path: p, Board: true}
	for _, store := range []core.SavedFilters{tasks, board} {
		if err := store.Save("default", "initial"); err != nil {
			t.Fatal(err)
		}
		if err := store.TogglePin("default"); err != nil {
			t.Fatal(err)
		}
	}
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
			if b, err := os.ReadFile(p); err == nil && !json.Valid(b) {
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
			store := core.SavedFilters{Path: p, Board: i%2 == 0}
			for try := 0; try < 100; try++ { // the lock wait is short (500 ms): a busy answer is retried, as a person would
				if err = store.Save(fmt.Sprintf("w%02d", i), "release notes"); !errors.Is(err, core.ErrFiltersBusy) {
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
	for _, store := range []core.SavedFilters{tasks, board} {
		if got := len(store.List()); got != n/2+1 {
			t.Errorf("Board=%v: %d entries after concurrent saves", store.Board, got)
		}
		requireSavedPin(t, store, "default", "initial")
	}
}

func TestSavedFiltersSeparateBoardNamesAndShareBound(t *testing.T) {
	tasks, path := filtersAt(t)
	board := core.SavedFilters{Path: path, Board: true}
	if err := tasks.Save("mine", "who:me"); err != nil {
		t.Fatal(err)
	}
	if err := board.Save("mine", "channel:ui"); err != nil {
		t.Fatal(err)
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
	if err := tasks.TogglePin("mine"); err != nil {
		t.Fatal(err)
	}
	if err := board.Delete("mine"); err != nil || board.Pin("mine", true) == nil || len(tasks.List()) != 1 {
		t.Fatalf("domain-specific delete failed: %v", err)
	}
	requireSavedPin(t, tasks, "mine", "who:me")
}

func writeFiltersFixture(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func requireSavedPin(t *testing.T, store core.SavedFilters, name, q string) {
	t.Helper()
	pin, ok := store.Pinned()
	if !ok || !pin.Pinned || pin.Name != name || pin.Query != q || pin.Board != store.Board {
		t.Fatalf("Board=%v: got pin %+v (%v), want %q with query %q", store.Board, pin, ok, name, q)
	}
}

func TestSavedFiltersMigrateVersionOneEntries(t *testing.T) {
	tasks, path := filtersAt(t)
	board := core.SavedFilters{Path: path, Board: true}
	writeFiltersFixture(t, path, `{"schema_version":1,"filters":[
		{"name":"plain","query":"status:open"},
		{"name":"zebra","query":"status:closed","pinned":true},
		{"name":"default","query":"status:blocked","pinned":true},
		{"name":"default","query":"channel:dev","board":true,"pinned":true}
	]}`)
	if sf, ok := tasks.Get("plain"); !ok || sf.Query != "status:open" {
		t.Fatalf("legacy Tasks entry = %+v, %v", sf, ok)
	}
	requireSavedPin(t, tasks, "default", "status:blocked")
	requireSavedPin(t, board, "default", "channel:dev")
	if err := tasks.Save("plain", "status:open label:ui"); err != nil {
		t.Fatal(err)
	}
	var olderReader struct {
		Version int                `json:"schema_version"`
		Filters []core.SavedFilter `json:"filters"`
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &olderReader); err != nil || olderReader.Version != 1 || len(olderReader.Filters) != 3 {
		t.Fatalf("legacy Tasks layout changed: %+v, %v", olderReader, err)
	}
	for _, sf := range olderReader.Filters {
		if sf.Board || sf.Pinned {
			t.Fatalf("unexpected inline flags: %+v", sf)
		}
	}
	requireSavedPin(t, tasks, "default", "status:blocked")
	requireSavedPin(t, board, "default", "channel:dev")
}

func TestSavedFiltersIgnoreBadPinReferencesIndependently(t *testing.T) {
	for _, tc := range []struct {
		name, refs string
		board      bool
	}{
		{"wrong-type Kanban", `"kanban_pin":{"name":"task"},"board_pin":"thread"`, false},
		{"stale Board", `"kanban_pin":"task","board_pin":"missing"`, true},
		{"invalid Board query", `"kanban_pin":"task","board_pin":"invalid"`, true},
		{"null Board", `"kanban_pin":"task","board_pin":null`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tasks, path := filtersAt(t)
			board := core.SavedFilters{Path: path, Board: true}
			writeFiltersFixture(t, path, `{"schema_version":1,"filters":[{"name":"task","query":"status:open"}],
				"board_filters":[{"name":"thread","query":"channel:dev"},{"name":"invalid","query":"status:open"}],`+tc.refs+`}`)
			if len(tasks.List()) != 1 || len(board.List()) != 2 {
				t.Fatalf("bad pin hid entries: Tasks=%+v Board=%+v", tasks.List(), board.List())
			}
			bad := tasks
			if tc.board {
				bad = board
				requireSavedPin(t, tasks, "task", "status:open")
			} else {
				requireSavedPin(t, board, "thread", "channel:dev")
			}
			if pin, ok := bad.Pinned(); ok {
				t.Fatalf("restored an unusable pin: %+v", pin)
			}
		})
	}
}

func TestSavedFiltersPinChangesUseCurrentState(t *testing.T) {
	tasks, path := filtersAt(t)
	other := core.SavedFilters{Path: path}
	for _, name := range []string{"first", "second"} {
		if err := tasks.Save(name, "status:open"); err != nil {
			t.Fatal(err)
		}
	}
	if err := tasks.TogglePin("first"); err != nil {
		t.Fatal(err)
	}
	if err := other.TogglePin("second"); err != nil {
		t.Fatal(err)
	}
	requireSavedPin(t, tasks, "second", "status:open")
	if err := tasks.TogglePin("second"); err != nil {
		t.Fatal(err)
	}
	if pin, ok := other.Pinned(); ok || len(other.List()) != 2 {
		t.Fatalf("unpin should keep both entries, got pin %+v and list %+v", pin, other.List())
	}
	if err := tasks.TogglePin("second"); err != nil {
		t.Fatal(err)
	}
	if err := other.Delete("second"); err != nil {
		t.Fatal(err)
	}
	if err := tasks.TogglePin("second"); err == nil {
		t.Fatal("pin toggle revived a selection deleted by another store")
	}
	if err := tasks.Save("second", "status:blocked"); err != nil {
		t.Fatal(err)
	}
	if pin, ok := other.Pinned(); ok {
		t.Fatalf("the deleted pin survived: %+v", pin)
	}
}

func TestSavedFiltersConcurrentDeletionClearsPin(t *testing.T) {
	f, path := filtersAt(t)
	if err := f.Save("default", "status:open"); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	toggled := make(chan error, 1)
	go func() {
		<-start
		toggled <- (core.SavedFilters{Path: path}).TogglePin("default")
	}()
	close(start)
	deleteErr := f.Delete("default")
	toggleErr := <-toggled
	if deleteErr != nil {
		t.Fatal(deleteErr)
	}
	if toggleErr != nil && toggleErr.Error() != "saved filters: no filter named default" {
		t.Fatal(toggleErr)
	}
	if err := f.Save("default", "status:blocked"); err != nil {
		t.Fatal(err)
	}
	if pin, ok := f.Pinned(); ok {
		t.Fatalf("concurrent deletion left a pin for the recreated name: %+v", pin)
	}
}

func TestSavedFiltersBoardSaveRejectsTasksPredicates(t *testing.T) {
	tasks, path := filtersAt(t)
	board := core.SavedFilters{Path: path, Board: true}
	if err := tasks.Save("mine", "status:open"); err != nil {
		t.Fatal(err)
	}
	if err := board.Save("mine", "channel:dev status:open"); err == nil {
		t.Fatal("saved a Tasks predicate in the Board collection")
	}
	if len(board.List()) != 0 || len(tasks.List()) != 1 {
		t.Fatalf("rejected save changed entries: Tasks=%+v Board=%+v", tasks.List(), board.List())
	}
}
