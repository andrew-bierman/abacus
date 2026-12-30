package rex

import (
	"strings"

	"github.com/andrew-bierman/abacus/internal/core"
)

// session is one Rex session with its text already made safe: the label is chosen by whoever
// created the session (any program in the terminal can), so it is never trusted.
type session struct {
	ID    string
	Label string // what is shown: bounded
	text  string // the whole label, sanitized: what matching looks at, so clipping never hides an id
}

// maxSessions bounds how many sessions of one host are looked at.
const maxSessions = 500

func cleanSession(id, label string) session {
	text := core.Sanitize(label)
	return session{ID: core.ClipRunes(core.Sanitize(id), core.MaxIDRunes), Label: core.ClipRunes(text, core.MaxLabelRunes), text: text}
}

// block is one terminal pane with its label made safe, like a session.
type block struct {
	ID   string
	text string
}

// window is one Rex window (a tab) with its label made safe, and the pane it focuses (what a jump goes to).
type window struct {
	Focused string
	text    string
}

// matchLabel says how a pane, window or session label names an item. Beyond the plain match it knows
// two labels other Rex tools give their work: rex-worktree-ops names the agent pane of a worktree
// `wt.<slug>.agent` (the slug is the branch, lower-cased), and firstmate names a window `fm-<id>`.
// The slug or id is then matched like a label of its own, so the item's id must be the whole slug
// (`bd-7` for slug `bd-7`, not `bd-7-fix`). The dev and tests panes of a worktree claim nothing, so
// one worktree never makes an item ambiguous. The prefix `wt` is the tool's default.
func matchLabel(text, id string, conventions []string) (core.PlacementMatch, bool) {
	return matchLabelWith(text, strings.ToLower(strings.TrimSpace(text)), core.NewLabelMatcher(id, conventions))
}

// matchLabelWith is matchLabel with the id's matcher prepared and the label lower-cased once, so
// placing many items over many panes does not redo either per pair. low is the lower-cased, trimmed text.
func matchLabelWith(text, low string, lm core.LabelMatcher) (core.PlacementMatch, bool) {
	if m, ok := lm.MatchLower(low); ok {
		return m, true
	}
	// Lower-casing works rune by rune, so the lower-cased inner label is the slice of low between
	// the (ASCII, case-sensitive) wrapper, and no new string is built for it.
	l := strings.TrimSpace(text)
	switch {
	case strings.HasPrefix(l, "wt.") && strings.HasSuffix(l, ".agent") && len(l) > len("wt..agent"):
		return lm.MatchLower(strings.TrimSpace(low[len("wt.") : len(low)-len(".agent")]))
	case strings.HasPrefix(l, "fm-") && len(l) > len("fm-"):
		return lm.MatchLower(strings.TrimSpace(low[len("fm-"):]))
	}
	return "", false
}

// maxBlockSessions bounds how many sessions of one host have their panes read, and maxBlocks how
// many panes of one session are looked at.
const (
	maxBlockSessions = 24
	maxBlocks        = 200
)

// place finds where an item lives among a host's sessions: a session named for it, or a pane named
// for it (a pane opened for the item carries its id as its label). A pane is the more exact claim,
// so a session that holds one is reported with that pane and its own name is not a second claim.
// One claimant is a placement; two or more is an ambiguity with every candidate, never a silent
// pick; none is neither.
func place(it core.WorkspaceItem, sessions []session, blocks map[string][]block, conventions []string) (*core.Placement, *core.Ambiguity) {
	return placeIn(it, sessions, blocks, nil, conventions)
}

// placeIn is place that also looks at window (tab) labels: after the panes, before the session's own
// name, a window named for the item is the claim, and a jump goes to the pane it focuses.
func placeIn(it core.WorkspaceItem, sessions []session, blocks map[string][]block, windows map[string][]window, conventions []string) (*core.Placement, *core.Ambiguity) {
	return newPlacer(sessions, blocks, windows, conventions).place(it)
}

// placer places many items among one host's sessions. It lower-cases every label once, where
// placing item by item would lower-case each of the host's (up to maxBlockSessions x maxBlocks)
// pane labels again for every item.
type placer struct {
	sessions    []session
	blocks      map[string][]block
	windows     map[string][]window
	conventions []string
	sessLow     []string
	blockLow    map[string][]string
	winLow      map[string][]string
}

func lowerLabel(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func newPlacer(sessions []session, blocks map[string][]block, windows map[string][]window, conventions []string) *placer {
	p := &placer{sessions: sessions, blocks: blocks, windows: windows, conventions: conventions,
		sessLow: make([]string, len(sessions)), blockLow: make(map[string][]string, len(blocks)), winLow: make(map[string][]string, len(windows))}
	for i, s := range sessions {
		p.sessLow[i] = lowerLabel(s.text)
		if _, done := p.blockLow[s.ID]; done {
			continue
		}
		bl := make([]string, len(blocks[s.ID]))
		for j, b := range blocks[s.ID] {
			bl[j] = lowerLabel(b.text)
		}
		p.blockLow[s.ID] = bl
		wl := make([]string, len(windows[s.ID]))
		for j, w := range windows[s.ID] {
			wl[j] = lowerLabel(w.text)
		}
		p.winLow[s.ID] = wl
	}
	return p
}

func (p *placer) place(it core.WorkspaceItem) (*core.Placement, *core.Ambiguity) {
	lm := core.NewLabelMatcher(it.ID, p.conventions)
	var cands []core.Placement
	for si, s := range p.sessions {
		found := false
		bl := p.blockLow[s.ID]
		for bi, b := range p.blocks[s.ID] {
			m, ok := matchLabelWith(b.text, bl[bi], lm)
			if !ok {
				continue
			}
			found = true
			cands = append(cands, core.Placement{ID: core.PlacementID(it, it.Host, s.ID+"/"+b.ID), Item: it, Host: it.Host, Session: s.ID, Label: s.Label, Block: b.ID, Match: m})
		}
		if found {
			continue
		}
		wl := p.winLow[s.ID]
		for wi, w := range p.windows[s.ID] {
			if m, ok := matchLabelWith(w.text, wl[wi], lm); ok {
				found = true
				cands = append(cands, core.Placement{ID: core.PlacementID(it, it.Host, s.ID+"/"+w.Focused), Item: it, Host: it.Host, Session: s.ID, Tab: core.ClipRunes(w.text, core.MaxLabelRunes), Label: s.Label, Block: w.Focused, Match: m})
			}
		}
		if found {
			continue
		}
		if m, ok := matchLabelWith(s.text, p.sessLow[si], lm); ok {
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
