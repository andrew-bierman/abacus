package core_test

import (
	"math/rand"
	"strings"
	"testing"
	"unicode"

	"github.com/andrew-bierman/abacus/internal/core"
)

func legacyIsIDRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_'
}

func legacyAlnum(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// legacyMatchSessionLabel is the implementation LabelMatcher replaced, kept as the oracle.
func legacyMatchSessionLabel(label, id string, conventions []string) (core.PlacementMatch, bool) {
	l, want := strings.ToLower(strings.TrimSpace(label)), strings.ToLower(strings.TrimSpace(id))
	if len([]rune(want)) < 2 {
		return "", false
	}
	for _, c := range core.ValidConventions(conventions) {
		if l == strings.ReplaceAll(strings.ToLower(c), "{id}", want) {
			return core.MatchExact, true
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
			r := []rune(l[:i])
			before = !legacyIsIDRune(r[len(r)-1])
		}
		if end < len(l) {
			r := []rune(l[end:])
			after = !legacyIsIDRune(r[0])
			if r[0] == '.' && len(r) > 1 && legacyAlnum(r[1]) {
				after = false
			}
		}
		if before && after {
			return core.MatchLabel, true
		}
		from = i + 1
		for from < len(l) && l[from]&0xC0 == 0x80 {
			from++
		}
	}
}

func TestLabelMatcherMatchesLegacy(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	alphabet := []string{"a", "B", "1", "-", "_", ".", " ", "·", "é", "İ", "\xff", "bd-1", "BD-1", "lam-1", "Lambe · ", "wt.", "x"}
	ids := []string{"bd-1", "BD-1", "lam-1", "a", "", " ", "é1", "İ1", "x.y", "ab"}
	convs := [][]string{nil, {"{id}"}, {"[{id}]", "Agent/{id}"}, {"nope"}}
	gen := func() string {
		var b strings.Builder
		for n := rng.Intn(9); n > 0; n-- {
			b.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		return b.String()
	}
	for range 20000 {
		label, id, conv := gen(), ids[rng.Intn(len(ids))], convs[rng.Intn(len(convs))]
		wm, wok := legacyMatchSessionLabel(label, id, conv)
		gm, gok := core.MatchSessionLabel(label, id, conv)
		if wm != gm || wok != gok {
			t.Fatalf("label=%q id=%q conv=%v: legacy %q,%v new %q,%v", label, id, conv, wm, wok, gm, gok)
		}
		lm := core.NewLabelMatcher(id, conv)
		if m, ok := lm.MatchLower(strings.ToLower(strings.TrimSpace(label))); m != wm || ok != wok {
			t.Fatalf("MatchLower label=%q id=%q: %q,%v want %q,%v", label, id, m, ok, wm, wok)
		}
	}
}
