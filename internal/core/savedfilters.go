package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/andrew-bierman/abacus/internal/query"
)

// Saved filters are named Tasks or Board queries the user keeps. They live in abacus's own config
// directory, never in a tracker directory, and are written atomically under a lock.

const (
	// MaxSavedFilters bounds the list; a save past it is refused rather than dropping an older one.
	MaxSavedFilters = 50
	// MaxSavedFilterName is the longest name in characters.
	MaxSavedFilterName = 32
	maxFiltersFile     = 1 << 20
)

// filterNameRE: a letter or digit first, then letters, digits, space and . _ -.
var filterNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]*$`)

// ErrFiltersBusy is a saved-filters file another process holds: nothing was changed.
var ErrFiltersBusy = errors.New("saved filters are busy in another abacus, so nothing was changed")

// SavedFilter is one named query.
type SavedFilter struct {
	Name   string `json:"name"`
	Query  string `json:"query"`
	Board  bool   `json:"board,omitempty"` // absent in existing Tasks filters
	Pinned bool   `json:"pinned,omitempty"`
}

// SavedFilters reads and writes the file at Path. The zero value keeps nothing (a demo session).
type SavedFilters struct {
	Path  string
	Board bool // Tasks and Kanban share names; Board has its own names in the same bounded file.
}

type filtersFile struct {
	SchemaVersion int             `json:"schema_version"`
	Filters       []SavedFilter   `json:"filters"`
	BoardFilters  []SavedFilter   `json:"board_filters,omitempty"`
	KanbanPin     json.RawMessage `json:"kanban_pin,omitempty"`
	BoardPin      json.RawMessage `json:"board_pin,omitempty"`
}

// DefaultSavedFiltersPath is $XDG_CONFIG_HOME/abacus/saved-filters.json or ~/.config/abacus/saved-filters.json.
func DefaultSavedFiltersPath() (string, error) {
	d, err := xdgDir("XDG_CONFIG_HOME", ".config")
	if err != nil {
		return "", errors.New("saved filters: no home directory to keep them in")
	}
	return filepath.Join(d, "saved-filters.json"), nil
}

// DefaultSavedFilters is the store at the default path; without a usable home it keeps nothing.
func DefaultSavedFilters() SavedFilters {
	p, err := DefaultSavedFiltersPath()
	if err != nil {
		return SavedFilters{}
	}
	return SavedFilters{Path: p}
}

// ValidFilterName reports why name cannot name a saved filter ("" when it can).
func ValidFilterName(name string) string {
	switch {
	case name == "" || strings.TrimSpace(name) != name:
		return "a name has no leading or trailing space and is not empty"
	case utf8.RuneCountInString(name) > MaxSavedFilterName:
		return fmt.Sprintf("a name is at most %d characters", MaxSavedFilterName)
	case !filterNameRE.MatchString(name):
		return "a name starts with a letter or digit and holds letters, digits, space, . _ -"
	}
	return ""
}

// read loads both collections. An oversized or corrupt file reads as empty and is backed up on save.
func (f SavedFilters) read() (list []SavedFilter, corrupt bool, err error) {
	if f.Path == "" {
		return nil, false, nil
	}
	file, err := os.Open(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, maxFiltersFile+1))
	if err != nil {
		return nil, false, err
	}
	var ff filtersFile
	if len(b) > maxFiltersFile || json.Unmarshal(b, &ff) != nil {
		return nil, true, nil
	}
	for _, s := range ff.BoardFilters {
		s.Board = true
		ff.Filters = append(ff.Filters, s)
	}
	for _, s := range ff.Filters { // never trust the file: only valid entries are shown
		if ValidFilterName(s.Name) == "" && utf8.RuneCountInString(s.Query) <= query.MaxLen && Sanitize(s.Query) == s.Query && !slices.ContainsFunc(list, func(x SavedFilter) bool { return x.Name == s.Name && x.Board == s.Board }) {
			list = append(list, s)
			if len(list) == MaxSavedFilters {
				break
			}
		}
	}
	restoreFilterPin(list, false, ff.KanbanPin)
	restoreFilterPin(list, true, ff.BoardPin)
	return list, false, nil
}

// A named pin takes precedence over legacy inline flags, even when the reference is invalid.
// When migrating multiple inline pins, keep the first usable one in the old picker order.
func restoreFilterPin(list []SavedFilter, board bool, ref json.RawMessage) {
	var name string
	if ref != nil {
		_ = json.Unmarshal(ref, &name)
	}
	var pin *SavedFilter
	for i := range list {
		s := &list[i]
		if s.Board != board {
			continue
		}
		candidate := s.Name == name
		if ref == nil {
			candidate = s.Pinned
		}
		s.Pinned = false
		if candidate && (pin == nil || s.Name < pin.Name) && s.validPin() {
			pin = s
		}
	}
	if pin != nil {
		pin.Pinned = true
	}
}

func (s SavedFilter) validPin() bool {
	q, err := parseSavedFilter(s.Board, s.Query)
	return err == nil && !q.Empty()
}

func parseSavedFilter(board bool, q string) (query.Query, error) {
	if board {
		return query.ParseBoard(q)
	}
	return query.Parse(q)
}

// List shows this domain's pins first, then other filters, each group sorted by name.
func (f SavedFilters) List() []SavedFilter {
	list, _, _ := f.read()
	list = slices.DeleteFunc(list, func(sf SavedFilter) bool { return sf.Board != f.Board })
	slices.SortFunc(list, func(a, b SavedFilter) int {
		if a.Pinned == b.Pinned {
			return strings.Compare(a.Name, b.Name)
		}
		if a.Pinned {
			return -1
		}
		return 1
	})
	return list
}

// Get is the query saved under name.
func (f SavedFilters) Get(name string) (SavedFilter, bool) {
	for _, s := range f.List() {
		if s.Name == name {
			return s, true
		}
	}
	return SavedFilter{}, false
}

// Pinned returns this collection's usable startup filter, if it has one.
func (f SavedFilters) Pinned() (SavedFilter, bool) {
	list, _, _ := f.read()
	for _, s := range list {
		if s.Board == f.Board && s.Pinned {
			return s, true
		}
	}
	return SavedFilter{}, false
}

func (f SavedFilters) index(list []SavedFilter, name string) int {
	return slices.IndexFunc(list, func(s SavedFilter) bool { return s.Name == name && s.Board == f.Board })
}

// Save stores query under name, replacing a filter of that name. The query must parse.
func (f SavedFilters) Save(name, q string) error {
	if why := ValidFilterName(name); why != "" {
		return errors.New("saved filters: " + why)
	}
	q = strings.TrimSpace(q)
	if q == "" {
		return errors.New("saved filters: there is no query to save")
	}
	if utf8.RuneCountInString(q) > query.MaxLen || Sanitize(q) != q {
		return errors.New("saved filters: the query is too long or holds control characters")
	}
	if _, err := parseSavedFilter(f.Board, q); err != nil {
		return fmt.Errorf("saved filters: the query does not parse: %w", err)
	}
	return f.update(func(list []SavedFilter) ([]SavedFilter, error) {
		if i := f.index(list, name); i >= 0 {
			list[i].Query = q
			return list, nil
		}
		if len(list) >= MaxSavedFilters {
			return nil, fmt.Errorf("saved filters: at most %d are kept: delete one first", MaxSavedFilters)
		}
		return append(list, SavedFilter{Name: name, Query: q, Board: f.Board}), nil
	})
}

// Pin sets the collection's startup filter or clears it if name is currently pinned.
func (f SavedFilters) Pin(name string, pinned bool) error {
	return f.changePin(name, func(bool) bool { return pinned })
}

// TogglePin uses the pin on disk to change or clear the collection's startup filter.
func (f SavedFilters) TogglePin(name string) error {
	return f.changePin(name, func(pinned bool) bool { return !pinned })
}

func (f SavedFilters) changePin(name string, shouldPin func(bool) bool) error {
	return f.update(func(list []SavedFilter) ([]SavedFilter, error) {
		i := f.index(list, name)
		if i < 0 {
			return nil, errors.New("saved filters: no filter named " + Sanitize(name))
		}
		pinned := shouldPin(list[i].Pinned)
		if pinned {
			if !list[i].validPin() {
				return nil, errors.New("saved filters: the filter has no valid query to pin")
			}
			for j := range list {
				if list[j].Board == f.Board {
					list[j].Pinned = false
				}
			}
		}
		list[i].Pinned = pinned
		return list, nil
	})
}

// Delete removes the filter saved under name.
func (f SavedFilters) Delete(name string) error {
	return f.update(func(list []SavedFilter) ([]SavedFilter, error) {
		i := f.index(list, name)
		if i < 0 {
			return nil, errors.New("saved filters: no filter named " + Sanitize(name))
		}
		return slices.Delete(list, i, i+1), nil
	})
}

// update applies fn to the stored list under a lock and writes the result atomically (temp file,
// fsync, rename, directory fsync, mode 0600). An unusable file is kept as <name>.corrupt first.
func (f SavedFilters) update(fn func([]SavedFilter) ([]SavedFilter, error)) error {
	if f.Path == "" {
		return errors.New("saved filters: not kept in this session")
	}
	if !filepath.IsAbs(f.Path) {
		return errors.New("saved filters: the path must be absolute")
	}
	if underTrackerDir(f.Path) {
		return errors.New("saved filters: abacus does not write into a tracker directory")
	}
	if !UnixSafeguardsAvailable {
		return fmt.Errorf("saved filters: %w", errConfigLockUnsupported)
	}
	dir := filepath.Dir(f.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("saved filters: %w", err)
	}
	unlock, err := lockWithin(f.Path, 500*time.Millisecond)
	if errors.Is(err, errLockBusy) {
		return ErrFiltersBusy
	}
	if err != nil {
		return fmt.Errorf("saved filters: %w", err)
	}
	defer unlock()
	list, corrupt, err := f.read()
	if err != nil {
		return fmt.Errorf("saved filters: %w", err)
	}
	list, err = fn(list)
	if err != nil {
		return err
	}
	kept := f.Path + ".corrupt"
	if corrupt {
		if err := os.Rename(f.Path, kept); err != nil {
			return fmt.Errorf("saved filters: could not set the unreadable file aside: %w", err)
		}
	}
	slices.SortFunc(list, func(a, b SavedFilter) int { return strings.Compare(a.Name, b.Name) })
	if err := writeJSONAtomic(f.Path, encodeFilters(list)); err != nil {
		writeErr := errors.New(strings.Replace(err.Error(), "search history:", "saved filters:", 1))
		if corrupt {
			if restoreErr := os.Rename(kept, f.Path); restoreErr != nil {
				return errors.Join(writeErr, fmt.Errorf("saved filters: could not restore the unreadable file: %w", restoreErr))
			}
		}
		return writeErr
	}
	if corrupt {
		_ = os.Chmod(kept, 0o600)
	}
	return nil
}

func encodeFilters(list []SavedFilter) filtersFile {
	ff := filtersFile{SchemaVersion: 1, Filters: []SavedFilter{}}
	for _, s := range list {
		entry := SavedFilter{Name: s.Name, Query: s.Query}
		if s.Board {
			ff.BoardFilters = append(ff.BoardFilters, entry)
			if s.Pinned {
				ff.BoardPin, _ = json.Marshal(s.Name)
			}
		} else {
			ff.Filters = append(ff.Filters, entry)
			if s.Pinned {
				ff.KanbanPin, _ = json.Marshal(s.Name)
			}
		}
	}
	return ff
}
