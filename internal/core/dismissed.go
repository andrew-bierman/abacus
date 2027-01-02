package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"time"
)

// Dismissed remembers what the person put aside on the home screen, in the file at Path. Each key names
// one occurrence, so the same thing happening again is shown again. The zero value keeps nothing.
type Dismissed struct{ Path string }

// dismissedFor is how long a key is kept: what it names is long gone by then.
const dismissedFor = 30 * 24 * time.Hour

type dismissedFile struct {
	SchemaVersion int                  `json:"schema_version"`
	Keys          map[string]time.Time `json:"keys"`
}

// DefaultDismissed is the store in the state directory; without a usable home it keeps nothing.
func DefaultDismissed() Dismissed {
	d, err := xdgDir("XDG_STATE_HOME", filepath.Join(".local", "state"))
	if err != nil {
		return Dismissed{}
	}
	return Dismissed{Path: filepath.Join(d, "home-dismissed.json")}
}

func (d Dismissed) load() (map[string]time.Time, error) {
	if d.Path == "" {
		return nil, nil
	}
	b, err := os.ReadFile(d.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f dismissedFile
	if json.Unmarshal(b, &f) != nil {
		return nil, nil // a damaged file hides nothing
	}
	return f.Keys, nil
}

// Keys is what is put aside; a file that cannot be read puts nothing aside.
func (d Dismissed) Keys() map[string]bool {
	m, _ := d.load()
	out := make(map[string]bool, len(m))
	for k := range m {
		out[k] = true
	}
	return out
}

// Set puts key aside, or brings it back.
func (d Dismissed) Set(key string, aside bool, now time.Time) error {
	if d.Path == "" {
		return errors.New("there is no state folder to remember it in")
	}
	if err := os.MkdirAll(filepath.Dir(d.Path), 0o700); err != nil {
		return err
	}
	unlock, err := lockWithin(d.Path, 500*time.Millisecond)
	if err != nil {
		return err
	}
	defer unlock()
	m, err := d.load()
	if err != nil {
		return fmt.Errorf("the list could not be read, so nothing was changed: %w", err)
	}
	if m == nil {
		m = map[string]time.Time{}
	}
	maps.DeleteFunc(m, func(_ string, at time.Time) bool { return now.Sub(at) > dismissedFor })
	if aside {
		m[key] = now.UTC()
	} else {
		delete(m, key)
	}
	return writeJSONAtomic(d.Path, dismissedFile{SchemaVersion: 1, Keys: m})
}
