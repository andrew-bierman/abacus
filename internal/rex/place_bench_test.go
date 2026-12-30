package rex

import (
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// legacyMatchLabel is matchLabel as it was before labels were lower-cased once per host.
func legacyMatchLabel(text, id string, conventions []string) (core.PlacementMatch, bool) {
	if m, ok := core.MatchSessionLabel(text, id, conventions); ok {
		return m, true
	}
	l := strings.TrimSpace(text)
	switch {
	case strings.HasPrefix(l, "wt.") && strings.HasSuffix(l, ".agent") && len(l) > len("wt..agent"):
		return core.MatchSessionLabel(l[len("wt."):len(l)-len(".agent")], id, conventions)
	case strings.HasPrefix(l, "fm-") && len(l) > len("fm-"):
		return core.MatchSessionLabel(l[len("fm-"):], id, conventions)
	}
	return "", false
}

// placeLegacy is the pre-placer placeIn, kept as the oracle.
func placeLegacy(it core.WorkspaceItem, sessions []session, blocks map[string][]block, windows map[string][]window, conventions []string) (*core.Placement, *core.Ambiguity) {
	var cands []core.Placement
	for _, s := range sessions {
		found := false
		for _, b := range blocks[s.ID] {
			m, ok := legacyMatchLabel(b.text, it.ID, conventions)
			if !ok {
				continue
			}
			found = true
			cands = append(cands, core.Placement{ID: core.PlacementID(it, it.Host, s.ID+"/"+b.ID), Item: it, Host: it.Host, Session: s.ID, Label: s.Label, Block: b.ID, Match: m})
		}
		if found {
			continue
		}
		for _, w := range windows[s.ID] {
			if m, ok := legacyMatchLabel(w.text, it.ID, conventions); ok {
				found = true
				cands = append(cands, core.Placement{ID: core.PlacementID(it, it.Host, s.ID+"/"+w.Focused), Item: it, Host: it.Host, Session: s.ID, Tab: core.ClipRunes(w.text, core.MaxLabelRunes), Label: s.Label, Block: w.Focused, Match: m})
			}
		}
		if found {
			continue
		}
		if m, ok := legacyMatchLabel(s.text, it.ID, conventions); ok {
			cands = append(cands, core.Placement{ID: core.PlacementID(it, it.Host, s.ID), Item: it, Host: it.Host, Session: s.ID, Label: s.Label, Match: m})
		}
	}
	switch len(cands) {
	case 0:
		return nil, nil
	case 1:
		return &cands[0], nil
	}
	return nil, &core.Ambiguity{Item: it, Candidates: cands}
}

func placeFixture(nSess, nBlocks, nItems int) ([]session, map[string][]block, map[string][]window, []core.WorkspaceItem) {
	rng := rand.New(rand.NewSource(3))
	var ss []session
	blocks := map[string][]block{}
	wins := map[string][]window{}
	for i := range nSess {
		id := fmt.Sprintf("s%d", i)
		ss = append(ss, cleanSession(id, fmt.Sprintf("Session %d: Working on ABACUS things", i)))
		for j := range nBlocks {
			var label string
			switch rng.Intn(8) {
			case 5:
				label = fmt.Sprintf("  wt. AB-%d .agent ", rng.Intn(nItems*2))
			case 6:
				label = fmt.Sprintf("WT.ab-%d.agent İ ab-%d.1", rng.Intn(nItems*2), rng.Intn(nItems*2))
			case 7:
				label = fmt.Sprintf("fm- ab-%d.", rng.Intn(nItems*2))
			case 0:
				label = fmt.Sprintf("wt.ab-%d.agent", rng.Intn(nItems*2))
			case 1:
				label = fmt.Sprintf("ab-%d fix the Parser", rng.Intn(nItems*2))
			case 2:
				label = fmt.Sprintf("fm-ab-%d", rng.Intn(nItems*2))
			default:
				label = fmt.Sprintf("zsh — ~/Code/project-%d (build) %d", j, rng.Intn(100))
			}
			blocks[id] = append(blocks[id], block{ID: fmt.Sprintf("b%d", j), text: label})
		}
		wins[id] = []window{{Focused: "b0", text: fmt.Sprintf("Lambe · AB-%d", rng.Intn(nItems*2))}}
	}
	items := make([]core.WorkspaceItem, nItems)
	for i := range items {
		items[i] = core.WorkspaceItem{Kind: core.WorkspaceKind("task"), ID: fmt.Sprintf("ab-%d", i)}
	}
	return ss, blocks, wins, items
}

func TestPlacerMatchesLegacy(t *testing.T) {
	ss, blocks, wins, items := placeFixture(6, 40, 150)
	for _, conv := range [][]string{nil, {"[{id}]", "{id}"}} {
		pl := newPlacer(ss, blocks, wins, conv)
		for _, it := range items {
			wp, wa := placeLegacy(it, ss, blocks, wins, conv)
			gp, ga := pl.place(it)
			if !reflect.DeepEqual(wp, gp) || !reflect.DeepEqual(wa, ga) {
				t.Fatalf("item %s conv %v: legacy %v %v, placer %v %v", it.ID, conv, wp, wa, gp, ga)
			}
		}
	}
}

func BenchmarkPlaceItems(b *testing.B) {
	ss, blocks, wins, items := placeFixture(24, 200, 500)
	b.Run("legacy", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			for _, it := range items {
				placeLegacy(it, ss, blocks, wins, nil)
			}
		}
	})
	b.Run("placer", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			pl := newPlacer(ss, blocks, wins, nil)
			for _, it := range items {
				pl.place(it)
			}
		}
	})
}
