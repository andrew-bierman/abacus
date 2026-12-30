package core

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// DefaultLabelConventions are the session or tab labels that name an item exactly, as templates
// where {id} stands for the item's id: the bare id, and Lambe's window label "Lambe · <ISSUE>"
// (also written with a colon or a dash). They are data, so a deployment with another naming
// scheme passes its own list instead of changing code.
var DefaultLabelConventions = []string{"{id}", "Lambe · {id}", "Lambe: {id}", "Lambe - {id}"}

// ValidConventions keeps the templates that contain {id}; nil or an empty list gives the defaults.
func ValidConventions(in []string) []string {
	var out []string
	for _, c := range in {
		if c = strings.TrimSpace(c); strings.Contains(c, "{id}") {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return DefaultLabelConventions
	}
	return out
}

func isIDRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' }

func alnum(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// MatchSessionLabel says how a label names an id: exactly (one of the conventions), by containing
// the id as a whole word, or not at all. An id of one character never matches. A dot followed by a
// letter or digit continues the id (a child id "bd-1.2" is not "bd-1"), while a sentence-ending
// dot does not. Label and id are compared case-insensitively and trimmed; the label is whatever
// the caller has, so match on the full text and clip only what is shown.
func MatchSessionLabel(label, id string, conventions []string) (PlacementMatch, bool) {
	return NewLabelMatcher(id, conventions).MatchLower(strings.ToLower(strings.TrimSpace(label)))
}

// LabelMatcher is MatchSessionLabel for one id and one set of conventions, prepared once so a
// caller that tests the id against many labels (every pane of every session) lowercases the id and
// expands the conventions a single time. Pair it with labels the caller has already trimmed and
// lowercased once, since the labels are the repeated side.
type LabelMatcher struct {
	want  string
	exact []string
}

// NewLabelMatcher prepares id against conventions (nil or empty means DefaultLabelConventions). An
// id shorter than two characters gives a matcher that matches nothing.
func NewLabelMatcher(id string, conventions []string) LabelMatcher {
	want := strings.ToLower(strings.TrimSpace(id))
	if utf8.RuneCountInString(want) < 2 {
		return LabelMatcher{}
	}
	conv := ValidConventions(conventions)
	exact := make([]string, len(conv))
	for i, c := range conv {
		exact[i] = strings.ReplaceAll(strings.ToLower(c), "{id}", want)
	}
	return LabelMatcher{want: want, exact: exact}
}

// MatchLower is MatchSessionLabel for a label that is already trimmed and lower-cased.
func (m LabelMatcher) MatchLower(l string) (PlacementMatch, bool) {
	want := m.want
	if want == "" {
		return "", false
	}
	for _, e := range m.exact {
		if l == e {
			return MatchExact, true
		}
	}
	for from := 0; ; {
		i := strings.Index(l[from:], want)
		if i < 0 {
			return "", false
		}
		i += from
		end := i + len(want)
		before, after := true, true
		if i > 0 {
			r, _ := utf8.DecodeLastRuneInString(l[:i])
			before = !isIDRune(r)
		}
		if end < len(l) {
			r, size := utf8.DecodeRuneInString(l[end:])
			after = !isIDRune(r)
			if r == '.' && end+size < len(l) {
				if r2, _ := utf8.DecodeRuneInString(l[end+size:]); alnum(r2) {
					after = false
				}
			}
		}
		if before && after {
			return MatchLabel, true
		}
		from = i + 1
		for from < len(l) && l[from]&0xC0 == 0x80 { // never start inside a rune
			from++
		}
	}
}

// RexBin is the name of the workspace server's command line tool.
const RexBin = "rex"

// HandoffArgv is the command that hands a machine to the terminal workspace: the one source for
// the Queues handoff, the open plan and the demo. bin is the located binary, "" meaning RexBin.
func HandoffArgv(bin, host string) []string {
	if bin == "" {
		bin = RexBin
	}
	return []string{bin, "-S", host}
}

// A -S host is a name, user@name or name:port: dot-separated labels of letters, digits, hyphens
// and underscores (a label starts and ends with a letter or digit), an optional user of up to 32
// characters that does not start with a dash, and an optional port from 1 to 65535. Never a
// leading dash (it would be read as another option), a space, a bracketed address or any shell
// metacharacter. IPv6 literals are not accepted: configure a name.
var handoffHostRE = regexp.MustCompile(`^(?:[A-Za-z0-9_][A-Za-z0-9._-]{0,31}@)?` +
	`[A-Za-z0-9](?:[A-Za-z0-9_-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9_-]*[A-Za-z0-9])?)*` +
	`(?::([0-9]{1,5}))?$`)

// ValidHandoffHost reports whether host is safe to hand to `rex -S`: the single rule the adapter and
// every front-end that runs a handoff share.
func ValidHandoffHost(host string) bool {
	m := handoffHostRE.FindStringSubmatch(host)
	if m == nil || len(host) > MaxHostRunes {
		return false
	}
	if m[1] != "" {
		if port, _ := strconv.Atoi(m[1]); port < 1 || port > 65535 {
			return false
		}
	}
	return true
}
