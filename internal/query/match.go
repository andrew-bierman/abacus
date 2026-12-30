package query

import (
	"cmp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Value is a document's value for one field: any of the three views may be set.
type Value struct {
	Str     string   // optional single text value (avoids allocating a 1-element Strs slice)
	Strs    []string // text values (a task has one status and many labels); empty means "none"
	Bool    bool
	HasBool bool
	Num     int
	HasNum  bool
	Time    time.Time
	HasTime bool
}

// Doc is what Match needs from a searchable item. Each domain implements it over its own typed
// report rows, so the grammar knows nothing about tasks, threads or leases.
type Doc interface {
	// Field returns the value of a canonical field. ok is false when the document has no such
	// field at all (a lease has no label), which excludes it from any query that names the field;
	// a field that exists but is empty returns ok true and no values.
	Field(name string) (v Value, ok bool)
	// Text is what free words search: the fields a plain word may match.
	Text() []string
}

// TextFields is an optional interface a Doc may implement so Match can scan its searchable text
// fields by index without allocating a []string per document.
type TextFields interface {
	TextCount() int
	TextAt(i int) string
}

// Matcher is a Query compiled against a fixed anchor time so repeated Match calls over many
// documents avoid re-grouping predicates, map lookups, and re-parsing time/int/bool values.
// A Matcher is immutable and safe for concurrent use.
type Matcher struct {
	words  []compiledWord
	groups []compiledGroup
}

type compiledWord struct {
	text       string
	contiguous bool
	lowerASCII bool
}

type compiledGroup struct {
	field string
	kind  kind
	preds []compiledPred
}

type compiledPred struct {
	neg      bool
	op       Op
	ints     []int
	times    []time.Time
	bools    []bool
	strs     []string
	strASCII []bool
	hasNone  bool
}

// Compile prepares q for repeated matching anchored at now.
func (q Query) Compile(now time.Time) Matcher {
	var m Matcher
	if len(q.Words) > 0 {
		m.words = make([]compiledWord, len(q.Words))
		for i, w := range q.Words {
			m.words[i] = compiledWord{
				text:       w.Text,
				contiguous: w.Phrase || utf8.RuneCountInString(w.Text) > ShortWord,
				lowerASCII: isLowerASCII(w.Text),
			}
		}
	}
	if len(q.Preds) > 0 {
		m.groups = make([]compiledGroup, 0, len(q.Preds))
		for i, p := range q.Preds {
			if slices.ContainsFunc(q.Preds[:i], func(e Pred) bool { return e.Field == p.Field }) {
				continue
			}
			def := fields[p.Field]
			g := compiledGroup{field: p.Field, kind: def.kind}
			for _, qPred := range q.Preds[i:] {
				if qPred.Field != p.Field {
					continue
				}
				g.preds = append(g.preds, compilePred(p.Field, def.kind, qPred, now))
			}
			m.groups = append(m.groups, g)
		}
	}
	return m
}

func compilePred(field string, k kind, p Pred, now time.Time) compiledPred {
	cp := compiledPred{neg: p.Neg, op: p.Op}
	switch k {
	case kInt:
		cp.ints = make([]int, len(p.Values))
		for i, want := range p.Values {
			cp.ints[i], _ = parsePriority(want)
		}
	case kTime:
		cp.times = make([]time.Time, len(p.Values))
		for i, want := range p.Values {
			cp.times[i], _ = timeSpecFor(field, want, now)
		}
	case kBool:
		cp.bools = make([]bool, len(p.Values))
		for i, want := range p.Values {
			cp.bools[i], _ = parseBool(want)
		}
	default:
		cp.strs = make([]string, len(p.Values))
		cp.strASCII = make([]bool, len(p.Values))
		for i, want := range p.Values {
			if want == "none" {
				cp.hasNone = true
			}
			cp.strs[i] = want
			cp.strASCII[i] = isLowerASCII(want)
		}
	}
	return cp
}

// Empty reports whether m matches every document.
func (m Matcher) Empty() bool { return len(m.words) == 0 && len(m.groups) == 0 }

// Match reports whether d satisfies m.
func (m Matcher) Match(d Doc) bool {
	// Evaluate structured field predicates first: they are O(1) comparisons and
	// prune non-matching documents before scanning titles, labels, and bodies.
	for i := range m.groups {
		g := &m.groups[i]
		v, ok := d.Field(g.field)
		if !ok || !g.matches(v) {
			return false
		}
	}
	if len(m.words) > 0 {
		if tf, ok := d.(TextFields); ok {
			n := tf.TextCount()
			for i := range m.words {
				w := m.words[i]
				matched := false
				for j := 0; j < n; j++ {
					if matchCompiledWord(w, tf.TextAt(j)) {
						matched = true
						break
					}
				}
				if !matched {
					return false
				}
			}
		} else {
			texts := d.Text()
			for i := range m.words {
				w := m.words[i]
				matched := false
				for _, t := range texts {
					if matchCompiledWord(w, t) {
						matched = true
						break
					}
				}
				if !matched {
					return false
				}
			}
		}
	}
	return true
}

func (g *compiledGroup) matches(v Value) bool {
	alts, held := false, false
	for i := range g.preds {
		p := &g.preds[i]
		switch {
		case !p.neg && p.op == OpEq:
			alts = true
			if !held {
				held = p.holds(g.kind, v)
			}
		case p.holds(g.kind, v) == p.neg:
			return false
		}
	}
	return held || !alts
}

func (p *compiledPred) holds(k kind, v Value) bool {
	switch k {
	case kInt:
		if !v.HasNum {
			return false
		}
		for _, n := range p.ints {
			if cmpInt(v.Num, n, p.op) {
				return true
			}
		}
	case kTime:
		if !v.HasTime {
			return false
		}
		for _, t := range p.times {
			if cmpTime(v.Time, t, p.op) {
				return true
			}
		}
	case kBool:
		if !v.HasBool {
			return false
		}
		for _, b := range p.bools {
			if v.Bool == b {
				return true
			}
		}
	case kPrefix:
		for i, want := range p.strs {
			ascii := p.strASCII[i]
			if v.Str != "" && hasPrefixFold(v.Str, want, ascii) {
				return true
			}
			for _, s := range v.Strs {
				if hasPrefixFold(s, want, ascii) {
					return true
				}
			}
		}
	case kSub:
		for i, want := range p.strs {
			ascii := p.strASCII[i]
			if v.Str != "" && containsFold(v.Str, want, ascii) {
				return true
			}
			for _, s := range v.Strs {
				if containsFold(s, want, ascii) {
					return true
				}
			}
		}
	default:
		if p.hasNone && v.Str == "" && len(v.Strs) == 0 {
			return true
		}
		for i, want := range p.strs {
			ascii := p.strASCII[i]
			if v.Str != "" && equalFold(v.Str, want, ascii) {
				return true
			}
			for _, s := range v.Strs {
				if equalFold(s, want, ascii) {
					return true
				}
			}
		}
	}
	return false
}

// Match reports whether d satisfies q. now anchors durations such as 7d.
func (q Query) Match(d Doc, now time.Time) bool {
	if len(q.Words) > 0 {
		if tf, ok := d.(TextFields); ok {
			n := tf.TextCount()
			for _, w := range q.Words {
				cw := compiledWord{
					text:       w.Text,
					contiguous: w.Phrase || utf8.RuneCountInString(w.Text) > ShortWord,
					lowerASCII: isLowerASCII(w.Text),
				}
				matched := false
				for j := 0; j < n; j++ {
					if matchCompiledWord(cw, tf.TextAt(j)) {
						matched = true
						break
					}
				}
				if !matched {
					return false
				}
			}
		} else {
			texts := d.Text()
			for _, w := range q.Words {
				if !wordMatches(w, texts) {
					return false
				}
			}
		}
	}
	// This runs once per document of every list and search, so it groups the predicates by field in
	// place: the first one of a field answers for all of them.
	for i, p := range q.Preds {
		if slices.ContainsFunc(q.Preds[:i], func(e Pred) bool { return e.Field == p.Field }) {
			continue
		}
		v, ok := d.Field(p.Field)
		if !ok || !fieldMatches(p.Field, q.Preds[i:], v, now) {
			return false
		}
	}
	return true
}

func wordMatches(w Word, texts []string) bool {
	cw := compiledWord{
		text:       w.Text,
		contiguous: w.Phrase || utf8.RuneCountInString(w.Text) > ShortWord,
		lowerASCII: isLowerASCII(w.Text),
	}
	for _, t := range texts {
		if matchCompiledWord(cw, t) {
			return true
		}
	}
	return false
}

func matchCompiledWord(w compiledWord, t string) bool {
	if w.contiguous {
		return containsFold(t, w.text, w.lowerASCII)
	}
	return subsequenceFold(w.text, t, w.lowerASCII)
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func isLowerASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= utf8.RuneSelf || (b >= 'A' && b <= 'Z') {
			return false
		}
	}
	return true
}

func toLowerASCII(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

func equalFold(s, want string, wantLowerASCII bool) bool {
	if wantLowerASCII && isASCII(s) {
		if len(s) != len(want) {
			return false
		}
		for i := 0; i < len(s); i++ {
			if toLowerASCII(s[i]) != want[i] {
				return false
			}
		}
		return true
	}
	return strings.ToLower(s) == want
}

func hasPrefixFold(s, prefix string, prefixLowerASCII bool) bool {
	if prefixLowerASCII && isASCII(s) {
		if len(s) < len(prefix) {
			return false
		}
		for i := 0; i < len(prefix); i++ {
			if toLowerASCII(s[i]) != prefix[i] {
				return false
			}
		}
		return true
	}
	return strings.HasPrefix(strings.ToLower(s), prefix)
}

func containsFold(hay, needle string, needleLowerASCII bool) bool {
	if needle == "" {
		return true
	}
	if needleLowerASCII && isASCII(hay) {
		nLen := len(needle)
		if nLen > len(hay) {
			return false
		}
		c0 := needle[0]
		c0Upper := c0
		if c0 >= 'a' && c0 <= 'z' {
			c0Upper = c0 - ('a' - 'A')
		}
		last := len(hay) - nLen
		for i := 0; i <= last; i++ {
			b := hay[i]
			if b != c0 && b != c0Upper {
				continue
			}
			j := 1
			for ; j < nLen; j++ {
				if toLowerASCII(hay[i+j]) != needle[j] {
					break
				}
			}
			if j == nLen {
				return true
			}
		}
		return false
	}
	return strings.Contains(strings.ToLower(hay), needle)
}

func subsequenceFold(needle, hay string, needleLowerASCII bool) bool {
	if needle == "" {
		return true
	}
	if needleLowerASCII && isASCII(hay) {
		ni := 0
		nLen := len(needle)
		for i := 0; i < len(hay); i++ {
			if toLowerASCII(hay[i]) == needle[ni] {
				ni++
				if ni == nLen {
					return true
				}
			}
		}
		return false
	}
	return subsequenceUTF8(needle, strings.ToLower(hay))
}

func subsequenceUTF8(needle, hay string) bool {
	if needle == "" {
		return true
	}
	want, size := utf8.DecodeRuneInString(needle)
	rest := needle[size:]
	for _, r := range hay {
		if r == want {
			if rest == "" {
				return true
			}
			want, size = utf8.DecodeRuneInString(rest)
			rest = rest[size:]
		}
	}
	return false
}

// fieldMatches applies every predicate of preds that is on field: the positive equality values are
// alternatives (OR), each comparison and each exclusion must also hold (AND).
func fieldMatches(field string, preds []Pred, v Value, now time.Time) bool {
	alts, held := false, false
	for _, p := range preds {
		switch {
		case p.Field != field:
		case !p.Neg && p.Op == OpEq:
			alts = true
			if !held {
				held = predHolds(field, p, v, now)
			}
		case predHolds(field, p, v, now) == p.Neg:
			return false
		}
	}
	return held || !alts
}

// predHolds is whether the (non-negated) predicate is true of v: any of its values for equality.
func predHolds(field string, p Pred, v Value, now time.Time) bool {
	def := fields[field]
	for _, want := range p.Values {
		switch def.kind {
		case kInt:
			n, _ := parsePriority(want)
			if v.HasNum && cmpInt(v.Num, n, p.Op) {
				return true
			}
		case kTime:
			t, _ := timeSpecFor(field, want, now)
			if v.HasTime && cmpTime(v.Time, t, p.Op) {
				return true
			}
		case kBool:
			if b, _ := parseBool(want); v.HasBool && v.Bool == b {
				return true
			}
		case kPrefix:
			ascii := isLowerASCII(want)
			if v.Str != "" && hasPrefixFold(v.Str, want, ascii) {
				return true
			}
			for _, s := range v.Strs {
				if hasPrefixFold(s, want, ascii) {
					return true
				}
			}
		case kSub:
			ascii := isLowerASCII(want)
			if v.Str != "" && containsFold(v.Str, want, ascii) {
				return true
			}
			for _, s := range v.Strs {
				if containsFold(s, want, ascii) {
					return true
				}
			}
		default:
			if want == "none" && v.Str == "" && len(v.Strs) == 0 {
				return true
			}
			ascii := isLowerASCII(want)
			if v.Str != "" && equalFold(v.Str, want, ascii) {
				return true
			}
			if hasStr(v.Strs, want, ascii) {
				return true
			}
		}
	}
	return false
}

func hasStr(strs []string, want string, wantLowerASCII bool) bool {
	for _, s := range strs {
		if equalFold(s, want, wantLowerASCII) {
			return true
		}
	}
	return false
}

// holds is whether a comparison result c (-1, 0, +1) satisfies op.
func holds(op Op, c int) bool {
	switch op {
	case OpLT:
		return c < 0
	case OpLE:
		return c <= 0
	case OpGT:
		return c > 0
	case OpGE:
		return c >= 0
	}
	return c == 0
}

func cmpInt(a, b int, op Op) bool { return holds(op, cmp.Compare(a, b)) }

func cmpTime(a, b time.Time, op Op) bool { return holds(op, a.Compare(b)) }
