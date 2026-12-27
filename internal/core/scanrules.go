package core

import (
	"fmt"
	"path/filepath"
	"strings"
)

// ScanRules are the user's own say over what the all-workspaces view lists. Exclude hides trackers; Include
// brings back one that the default rules skip (a folder starting with "_") or that Exclude matched. Both are
// global settings only: a cloned repository must not choose what is read. They never touch a tracker.
type ScanRules struct {
	Exclude []string
	Include []string
}

// MaxScanRules bounds each list.
const MaxScanRules = 256

// ValidScanRule checks one pattern: an absolute path or glob (matches that folder and everything under it), or
// a bare name glob without a slash (matches any folder of that name).
func ValidScanRule(p string) error {
	switch {
	case p == "" || Sanitize(p) != p:
		return fmt.Errorf("a pattern is a path or a name, got %q", Sanitize(p))
	case strings.Contains(p, "/") && !filepath.IsAbs(p):
		return fmt.Errorf("a pattern with a slash is an absolute path (or glob), got %q", p)
	}
	if _, err := filepath.Match(p, ""); err != nil {
		return fmt.Errorf("bad pattern %q: %v", p, err)
	}
	return nil
}

func matchRule(pat, dir string) bool {
	if !filepath.IsAbs(pat) {
		for el := range strings.SplitSeq(dir, string(filepath.Separator)) {
			if ok, _ := filepath.Match(pat, el); ok && el != "" {
				return true
			}
		}
		return false
	}
	pat = filepath.Clean(pat)
	if !strings.ContainsAny(pat, `*?[\`) { // a plain path: the folder itself or anything under it
		rest, ok := strings.CutPrefix(dir, pat)
		return ok && (rest == "" || rest[0] == filepath.Separator || pat[len(pat)-1] == filepath.Separator)
	}
	for d := dir; ; d = filepath.Dir(d) { // the folder itself or any folder above it
		if ok, _ := filepath.Match(pat, d); ok {
			return true
		}
		if d == filepath.Dir(d) {
			return false
		}
	}
}

func anyRule(rules []string, dir string) bool {
	for _, r := range rules {
		if matchRule(r, dir) {
			return true
		}
	}
	return false
}

// Excluded reports whether the user's rules hide dir.
func (r ScanRules) Excluded(dir string) bool {
	return anyRule(r.Exclude, dir) && !anyRule(r.Include, dir)
}

// IncludedDirs are the Include entries that name one folder (no glob): scanned as single trackers, so a
// folder the default rules skip can still be listed.
func (r ScanRules) IncludedDirs() []string {
	var out []string
	for _, p := range r.Include {
		if filepath.IsAbs(p) && !strings.ContainsAny(p, "*?[") {
			out = append(out, p)
		}
	}
	return out
}

// Apply drops the excluded projects and counts them in Excluded.
func (r ScanRules) Apply(d ProjectDiscovery) ProjectDiscovery {
	if len(r.Exclude) == 0 {
		return d
	}
	var keep []Project
	for _, p := range d.Projects {
		if r.Excluded(p.Dir) {
			d.Excluded++
			continue
		}
		keep = append(keep, p)
	}
	d.Projects = keep
	return d
}
