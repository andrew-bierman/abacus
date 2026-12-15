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

// Saved filters are named Tasks List, Kanban or Board queries the user keeps. They live in abacus's own config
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
	Path   string
	Board  bool // Selects the Board scope when Kanban is false.
	Kanban bool // Selects the Kanban scope.
}

type filtersFile struct {
	SchemaVersion int             `json:"schema_version"`
	Filters       []SavedFilter   `json:"filters"`
	KanbanFilters []SavedFilter   `json:"kanban_filters,omitempty"`
	Defaults      *filterDefaults `json:"pins,omitempty"`
}

type filterDefaults struct {
	Kanban string `json:"kanban,omitempty"`
	Board  string `json:"board,omitempty"`
}

func (d *filterDefaults) UnmarshalJSON(data []byte) error {
	var pins map[string]json.RawMessage
	if json.Unmarshal(data, &pins) == nil {
		// A malformed preference must not hide saved entries or the other preference.
		_ = json.Unmarshal(pins["kanban"], &d.Kanban)
		_ = json.Unmarshal(pins["board"], &d.Board)
	}
	return nil
}

func (f SavedFilters) entries(ff *filtersFile) *[]SavedFilter {
	if f.Kanban {
		return &ff.KanbanFilters
	}
	return &ff.Filters
}

func (f SavedFilters) defaultName(pins *filterDefaults) string {
	if pins == nil {
		return ""
	}
	if f.Kanban {
		return pins.Kanban
	}
	if f.Board {
		return pins.Board
	}
	return ""
}

func (f SavedFilters) setDefaultName(ff *filtersFile, name string) {
	if ff.Defaults == nil {
		ff.Defaults = &filterDefaults{}
	}
	if f.Kanban {
		ff.Defaults.Kanban = name
	} else {
		ff.Defaults.Board = name
	}
	if *ff.Defaults == (filterDefaults{}) {
		ff.Defaults = nil
	}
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

func (f SavedFilters) read() (filtersFile, bool, error) {
	if f.Path == "" {
		return filtersFile{}, false, nil
	}
	file, err := os.Open(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return filtersFile{}, false, nil
	}
	if err != nil {
		return filtersFile{}, false, err
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, maxFiltersFile+1))
	if err != nil {
		return filtersFile{}, false, err
	}
	var ff filtersFile
	if len(b) > maxFiltersFile || json.Unmarshal(b, &ff) != nil {
		return filtersFile{}, true, nil
	}
	ff.Filters = boundedFilters(ff.Filters, MaxSavedFilters, false)
	ff.KanbanFilters = boundedFilters(ff.KanbanFilters, MaxSavedFilters-len(ff.Filters), true)
	if ff.Defaults != nil {
		if ValidFilterName(ff.Defaults.Kanban) != "" {
			ff.Defaults.Kanban = ""
		}
		if ValidFilterName(ff.Defaults.Board) != "" {
			ff.Defaults.Board = ""
		}
		if *ff.Defaults == (filterDefaults{}) {
			ff.Defaults = nil
		}
	}
	return ff, false, nil
}

func boundedFilters(entries []SavedFilter, limit int, kanban bool) []SavedFilter {
	var list []SavedFilter
	for _, s := range entries {
		if len(list) == limit {
			break
		}
		if ValidFilterName(s.Name) != "" || !boundedFilterQuery(s.Query) {
			continue
		}
		if kanban {
			s.Board = false
		}
		if !slices.ContainsFunc(list, func(x SavedFilter) bool { return x.Name == s.Name && x.Board == s.Board }) {
			list = append(list, s)
		}
	}
	return list
}

// List shows picker favorites first, then other filters, each group sorted by name.
func (f SavedFilters) List() []SavedFilter {
	ff, _, _ := f.read()
	list := *f.entries(&ff)
	if !f.Kanban {
		list = slices.DeleteFunc(list, func(sf SavedFilter) bool { return sf.Board != f.Board })
	}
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

func (f SavedFilters) index(list []SavedFilter, name string) int {
	return slices.IndexFunc(list, func(s SavedFilter) bool {
		return s.Name == name && (f.Kanban || s.Board == f.Board)
	})
}

// Default returns this scope's valid startup filter, if one was explicitly selected.
func (f SavedFilters) Default() (SavedFilter, bool) {
	ff, _, _ := f.read()
	list := *f.entries(&ff)
	i := f.index(list, f.defaultName(ff.Defaults))
	if i < 0 || validateSavedQuery(list[i].Query) != nil {
		return SavedFilter{}, false
	}
	return list[i], true
}

// ToggleDefault sets a startup filter or clears it if it is already the default.
func (f SavedFilters) ToggleDefault(name string) error {
	if !f.Kanban && !f.Board {
		return errors.New("saved filters: startup defaults are available for Kanban and Board")
	}
	return f.update(func(ff *filtersFile) error {
		list := *f.entries(ff)
		i := f.index(list, name)
		if i < 0 {
			return missingSavedFilter(name)
		}
		if name == f.defaultName(ff.Defaults) {
			f.setDefaultName(ff, "")
			return nil
		}
		if err := validateSavedQuery(list[i].Query); err != nil {
			return err
		}
		f.setDefaultName(ff, name)
		return nil
	})
}

func boundedFilterQuery(q string) bool {
	return utf8.RuneCountInString(q) <= query.MaxLen && Sanitize(q) == q
}

func validateSavedQuery(q string) error {
	if strings.TrimSpace(q) == "" {
		return errors.New("saved filters: there is no query to save")
	}
	if !boundedFilterQuery(q) {
		return errors.New("saved filters: the query is too long or holds control characters")
	}
	if _, err := query.Parse(q); err != nil {
		return fmt.Errorf("saved filters: the query does not parse: %w", err)
	}
	return nil
}

func missingSavedFilter(name string) error {
	return errors.New("saved filters: no filter named " + Sanitize(name))
}

// Save stores query under name, replacing a filter of that name. The query must parse.
func (f SavedFilters) Save(name, q string) error {
	if why := ValidFilterName(name); why != "" {
		return errors.New("saved filters: " + why)
	}
	q = strings.TrimSpace(q)
	if err := validateSavedQuery(q); err != nil {
		return err
	}
	return f.update(func(ff *filtersFile) error {
		list := f.entries(ff)
		if i := f.index(*list, name); i >= 0 {
			(*list)[i].Query = q
			return nil
		}
		if len(ff.Filters)+len(ff.KanbanFilters) >= MaxSavedFilters {
			return fmt.Errorf("saved filters: at most %d are kept: delete one first", MaxSavedFilters)
		}
		// A missing default stays cleared when its name is reused.
		if name == f.defaultName(ff.Defaults) {
			f.setDefaultName(ff, "")
		}
		*list = append(*list, SavedFilter{Name: name, Query: q, Board: f.Board && !f.Kanban})
		return nil
	})
}

// Pin keeps the filter at the top of its picker across restarts.
func (f SavedFilters) Pin(name string, pinned bool) error {
	return f.updateFavorite(name, func(bool) bool { return pinned })
}

// TogglePin reverses the filter's picker favorite under the store lock.
func (f SavedFilters) TogglePin(name string) error {
	return f.updateFavorite(name, func(pinned bool) bool { return !pinned })
}

func (f SavedFilters) updateFavorite(name string, pinned func(bool) bool) error {
	return f.update(func(ff *filtersFile) error {
		list := *f.entries(ff)
		i := f.index(list, name)
		if i < 0 {
			return missingSavedFilter(name)
		}
		list[i].Pinned = pinned(list[i].Pinned)
		return nil
	})
}

// Delete removes the filter and clears its scope's startup default if it referred to that filter.
func (f SavedFilters) Delete(name string) error {
	return f.update(func(ff *filtersFile) error {
		list := f.entries(ff)
		i := f.index(*list, name)
		if i < 0 {
			return missingSavedFilter(name)
		}
		*list = slices.Delete(*list, i, i+1)
		if name == f.defaultName(ff.Defaults) {
			f.setDefaultName(ff, "")
		}
		return nil
	})
}

func (f SavedFilters) update(fn func(*filtersFile) error) error {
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
	ff, corrupt, err := f.read()
	if err != nil {
		return fmt.Errorf("saved filters: %w", err)
	}
	if err := fn(&ff); err != nil {
		return err
	}
	list := *f.entries(&ff)
	slices.SortFunc(list, func(a, b SavedFilter) int { return strings.Compare(a.Name, b.Name) })
	ff.SchemaVersion = 1
	encoded, err := json.MarshalIndent(ff, "", "  ")
	if err != nil {
		return fmt.Errorf("saved filters: %w", err)
	}
	if len(encoded)+1 > maxFiltersFile {
		return fmt.Errorf("saved filters: file would exceed %d bytes", maxFiltersFile)
	}
	var backup string
	if corrupt {
		backup, err = keepCorruptFilters(f.Path)
		if err != nil {
			return fmt.Errorf("saved filters: could not keep the unreadable file: %w", err)
		}
	}
	if err := writeJSONAtomic(f.Path, json.RawMessage(encoded)); err != nil {
		if backup != "" {
			_ = os.Remove(backup)
		}
		return errors.New(strings.Replace(err.Error(), "search history:", "saved filters:", 1))
	}
	if backup != "" {
		if info, err := os.Lstat(backup); err == nil && info.Mode().IsRegular() {
			_ = os.Chmod(backup, 0o600)
		}
	}
	return nil
}

// Keep the original inode until the atomic replacement succeeds. An oversized unreadable file
// can be preserved without reading its contents into memory or displacing an older backup.
func keepCorruptFilters(path string) (string, error) {
	backup := path + ".corrupt"
	if err := os.Link(path, backup); !errors.Is(err, os.ErrExist) {
		return backup, err
	}
	for n := 1; ; n++ {
		candidate := fmt.Sprintf("%s.%d", backup, n)
		if err := os.Link(path, candidate); !errors.Is(err, os.ErrExist) {
			return candidate, err
		}
	}
}
