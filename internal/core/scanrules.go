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

// ruleSet is one rule list compiled for many directories: literal names are a set lookup, plain paths are
// matched against the directory's own ancestors, and globs are tried only at the depth they can reach.
// Every directory gets the same answer matchRule would give; only the work per directory changes.
type ruleSet struct {
	raw       []string            // the rules as written, for directories the fast paths do not cover
	names     map[string]struct{} // bare names without glob characters
	nameGlobs []string            // bare names with glob characters
	paths     map[string]struct{} // clean absolute paths without glob characters
	prefixes  []string            // absolute paths ending in a separator (the root)
	children  map[string][]string // globs of a plain folder's direct children ("/a/b/old-*"), by that folder
	globs     map[int][]string    // other absolute globs by number of separators, when that fixes the depth
	anyDepth  []string            // absolute globs whose depth is not fixed by their text
}

func hasGlobMeta(s string) bool { return strings.ContainsAny(s, `*?[\`) }

func compileRules(rules []string) *ruleSet {
	rs := &ruleSet{raw: rules}
	for _, r := range rules {
		if !filepath.IsAbs(r) {
			if hasGlobMeta(r) {
				rs.nameGlobs = append(rs.nameGlobs, r)
				continue
			}
			if rs.names == nil {
				rs.names = map[string]struct{}{}
			}
			rs.names[r] = struct{}{}
			continue
		}
		pat := filepath.Clean(r)
		switch {
		case hasGlobMeta(pat):
			// "*" and "?" never cross a separator, so such a glob only reaches one depth
			if filepath.Separator == '/' && !strings.ContainsAny(pat, `[\`) {
				i := strings.LastIndexByte(pat, '/')
				if parent := pat[:i]; !hasGlobMeta(parent) {
					if rs.children == nil {
						rs.children = map[string][]string{}
					}
					rs.children[parent] = append(rs.children[parent], pat[i+1:])
					continue
				}
				if rs.globs == nil {
					rs.globs = map[int][]string{}
				}
				n := strings.Count(pat, "/")
				rs.globs[n] = append(rs.globs[n], pat)
			} else {
				rs.anyDepth = append(rs.anyDepth, pat)
			}
		case pat[len(pat)-1] == filepath.Separator:
			rs.prefixes = append(rs.prefixes, pat)
		default:
			if rs.paths == nil {
				rs.paths = map[string]struct{}{}
			}
			rs.paths[pat] = struct{}{}
		}
	}
	return rs
}

// matches reports whether any rule holds for dir.
func (rs *ruleSet) matches(dir string) bool {
	if len(rs.raw) == 0 {
		return false
	}
	if filepath.Separator != '/' || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return anyRule(rs.raw, dir) // relative or unclean input: the original walk
	}
	if len(rs.names) > 0 || len(rs.nameGlobs) > 0 {
		for el := range strings.SplitSeq(dir, "/") {
			if el == "" {
				continue
			}
			if _, ok := rs.names[el]; ok {
				return true
			}
			for _, g := range rs.nameGlobs {
				if ok, _ := filepath.Match(g, el); ok {
					return true
				}
			}
		}
	}
	for _, p := range rs.prefixes {
		if strings.HasPrefix(dir, p) {
			return true
		}
	}
	if len(rs.paths) == 0 && len(rs.children) == 0 && len(rs.globs) == 0 && len(rs.anyDepth) == 0 {
		return false
	}
	for d := dir; ; { // the folder itself, then each folder above it
		if _, ok := rs.paths[d]; ok {
			return true
		}
		if len(rs.children) > 0 {
			i := strings.LastIndexByte(d, '/')
			for _, g := range rs.children[d[:i]] {
				if ok, _ := filepath.Match(g, d[i+1:]); ok {
					return true
				}
			}
		}
		if len(rs.globs) > 0 {
			for _, g := range rs.globs[strings.Count(d, "/")] {
				if ok, _ := filepath.Match(g, d); ok {
					return true
				}
			}
		}
		for _, g := range rs.anyDepth {
			if ok, _ := filepath.Match(g, d); ok {
				return true
			}
		}
		if d == "/" {
			return false
		}
		if i := strings.LastIndexByte(d, '/'); i > 0 {
			d = d[:i]
		} else {
			d = "/"
		}
	}
}

// CompiledScanRules answers Excluded for many directories without re-reading the rule text each time.
type CompiledScanRules struct{ exclude, include *ruleSet }

// Compile prepares r for repeated Excluded calls.
func (r ScanRules) Compile() *CompiledScanRules {
	return &CompiledScanRules{exclude: compileRules(r.Exclude), include: compileRules(r.Include)}
}

// Excluded reports whether the user's rules hide dir; it always agrees with ScanRules.Excluded.
func (c *CompiledScanRules) Excluded(dir string) bool {
	return c.exclude.matches(dir) && !c.include.matches(dir)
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
	c := r.Compile()
	var keep []Project
	for _, p := range d.Projects {
		if c.Excluded(p.Dir) {
			d.Excluded++
			continue
		}
		keep = append(keep, p)
	}
	d.Projects = keep
	return d
}
