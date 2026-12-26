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
	Name    string `json:"name"`
	Query   string `json:"query"`
	Board   bool   `json:"board,omitempty"` // absent in existing Tasks filters
	Pinned  bool   `json:"pinned,omitempty"`
	Startup bool   `json:"startup,omitempty"`
}

// SavedFilters reads and writes the file at Path. The zero value keeps nothing (a demo session).
type SavedFilters struct {
	Path  string
	Board bool // Tasks and Kanban share names; Board has its own names in the same bounded file.
}

type filtersFile struct {
	SchemaVersion int           `json:"schema_version"`
	Filters       []SavedFilter `json:"filters"`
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

// readFile keeps the raw records so conflicting startup flags can be detected before filtering.
// Corrupt files read as empty and are set aside on a successful save. A file that is there but
// cannot be read (permissions, an I/O error) is an error: a reader shows nothing, and a writer
// must not replace what it could not see.
func (f SavedFilters) readFile() (ff filtersFile, corrupt bool, err error) {
	if f.Path == "" {
		return filtersFile{}, false, nil
	}
	fi, err := os.Stat(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return filtersFile{}, false, nil
	}
	if err != nil {
		return filtersFile{}, false, err
	}
	if !fi.Mode().IsRegular() {
		return filtersFile{}, false, nil
	}
	if fi.Size() > maxFiltersFile {
		return filtersFile{}, true, nil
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
	if len(b) > maxFiltersFile || json.Unmarshal(b, &ff) != nil {
		return filtersFile{}, true, nil
	}
	return ff, false, nil
}

func usableSavedFilters(raw []SavedFilter) (list []SavedFilter) {
	startupCount := make(map[bool]int, 2)
	for _, s := range raw {
		if s.Startup {
			startupCount[s.Board]++
		}
	}
	for _, s := range raw { // never trust the file: only valid entries are shown
		if ValidFilterName(s.Name) == "" && utf8.RuneCountInString(s.Query) <= query.MaxLen && Sanitize(s.Query) == s.Query && !slices.ContainsFunc(list, func(x SavedFilter) bool { return x.Name == s.Name && x.Board == s.Board }) {
			// Discard ambiguous startup choices before an ordinary write can leave a single flag.
			s.Startup = s.Startup && startupCount[s.Board] == 1 && hasStartupQuery(s.Query)
			list = append(list, s)
			if len(list) == MaxSavedFilters {
				break
			}
		}
	}
	return list
}

// List shows this domain's pins first, then other filters, each group sorted by name.
func (f SavedFilters) List() []SavedFilter {
	ff, _, _ := f.readFile()
	list := usableSavedFilters(ff.Filters)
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

func (f SavedFilters) index(list []SavedFilter, name string) int {
	return slices.IndexFunc(list, func(s SavedFilter) bool { return s.Name == name && s.Board == f.Board })
}

// Startup returns this domain's startup choice if exactly one usable entry is flagged.
func (f SavedFilters) Startup() (SavedFilter, bool) {
	ff, _, _ := f.readFile()
	if ff.SchemaVersion != 1 {
		return SavedFilter{}, false
	}
	for _, s := range usableSavedFilters(ff.Filters) {
		if s.Board == f.Board && s.Startup {
			return s, true
		}
	}
	return SavedFilter{}, false
}

func hasStartupQuery(text string) bool {
	q, err := query.Parse(text)
	return err == nil && !q.Empty()
}

// SetStartup sets the named filter as the domain's only startup choice, or clears just that entry.
func (f SavedFilters) SetStartup(name string, startup bool) error {
	return f.update(func(list []SavedFilter) ([]SavedFilter, error) {
		i := f.index(list, name)
		if i < 0 {
			return nil, errors.New("saved filters: no filter named " + Sanitize(name))
		}
		if startup {
			if !hasStartupQuery(list[i].Query) {
				return nil, errors.New("saved filters: startup requires a valid nonempty query")
			}
			for j := range list {
				if list[j].Board == f.Board {
					list[j].Startup = false
				}
			}
		}
		list[i].Startup = startup
		return list, nil
	})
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
	if _, err := query.Parse(q); err != nil {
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

// Pin keeps the filter at the top of its picker across restarts.
func (f SavedFilters) Pin(name string, pinned bool) error {
	return f.update(func(list []SavedFilter) ([]SavedFilter, error) {
		if i := f.index(list, name); i >= 0 {
			list[i].Pinned = pinned
			return list, nil
		}
		return nil, errors.New("saved filters: no filter named " + Sanitize(name))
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
// fsync, rename, directory fsync, mode 0600). An unusable file is kept as <name>.corrupt (or .corrupt.N) first.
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
	ff, corrupt, err := f.readFile()
	if err != nil {
		return fmt.Errorf("saved filters: the file could not be read, so nothing was changed: %w", err)
	}
	list, err := fn(usableSavedFilters(ff.Filters))
	if err != nil {
		return err
	}
	if corrupt {
		real, err := writeTarget(f.Path) // through a symlink, so the link survives and its target is set aside
		if err != nil {
			return fmt.Errorf("saved filters: could not set the unreadable file aside: %w", err)
		}
		kept := corruptBackup(real)
		if err := os.Rename(real, kept); err != nil {
			return fmt.Errorf("saved filters: could not set the unreadable file aside: %w", err)
		}
		_ = os.Chmod(kept, 0o600)
	}
	slices.SortFunc(list, func(a, b SavedFilter) int { return strings.Compare(a.Name, b.Name) })
	if err := writeJSONAtomic(f.Path, filtersFile{SchemaVersion: 1, Filters: list}); err != nil {
		return errors.New(strings.Replace(err.Error(), "search history:", "saved filters:", 1))
	}
	return nil
}
