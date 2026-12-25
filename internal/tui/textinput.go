package tui

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/query"
)

// What a key adds to, or takes from, a text field. Every field uses these, so a paste and a backspace do the
// same thing wherever the person is typing.

// typedLine is the text a key adds to a one-line field. A paste can hold anything: its line breaks and tabs
// become one space each (dropped at the ends, where they are only how the text was copied), and every other
// control character goes.
func typedLine(k tea.KeyMsg) string {
	s := string(k.Runes)
	if !strings.ContainsFunc(s, unicode.IsControl) {
		return s
	}
	s = strings.ReplaceAll(strings.Trim(s, "\r\n"), "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
}

// typedText is the text a key adds to a field that may hold several lines. Terminals send a pasted line break
// as a carriage return, which a tracker refuses: it is stored as the line break it is.
func typedText(k tea.KeyMsg) string { return core.SanitizeText(string(k.Runes)) }

// typedQuery is a query with the key's text added, no longer than one rune past what is parsed: enough for
// the parser to say it is too long, and never a whole pasted file held and drawn on every frame.
func typedQuery(have string, k tea.KeyMsg) string {
	r := []rune(have + typedLine(k))
	return string(r[:min(len(r), query.MaxLen+1)])
}

// dropLast is s without the last character as a person sees it: an accent, a flag or a joined emoji goes in
// one press, not one code point at a time.
func dropLast(s string) string {
	at := strings.LastIndexByte(s, '\n') + 1 // a line break ends a character, so only the last line is walked
	if at == len(s) {
		return s[:max(len(s)-1, 0)]
	}
	last := at
	for at < len(s) {
		last = at
		c, _ := ansi.FirstGraphemeCluster(s[at:], ansi.GraphemeWidth)
		at += max(len(c), 1)
	}
	return s[:last]
}

// ---- several keys in one message

// isBurst reports whether a key message is several key presses read at once: Bubble Tea turns all the letters it
// finds in one read into a single message, so a key held down over a slow connection arrives as "jjj", which
// matches no binding. A paste is one message too, but it is marked as one and never acts as keys.
func isBurst(k tea.KeyMsg) bool {
	return k.Type == tea.KeyRunes && !k.Paste && !k.Alt && len(k.Runes) > 1
}

// runeOf is the message a letter pressed alone makes.
func runeOf(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }

// typer is implemented by sections with a text field: whether one has the keys now.
type typer interface{ typesText() bool }

// typesText is whether letters are text now. Capturing is not enough: a confirm screen captures too.
func (m *Model) typesText() bool {
	if m.welcome != nil || m.over != nil || m.settings != nil || m.showHelp || m.layerModal() {
		return false
	}
	if m.search != nil || m.prompt != nil {
		return true
	}
	t, ok := inner(m.active()).(typer)
	return ok && t.typesText()
}

// burst plays the keys of one message in turn, for as long as each finds the person browsing. The rest go no
// further than what the key before them opened: into a text field as text ("/wire" typed fast), and nowhere on
// any other screen, so that a y already read can never answer a question that was not on screen yet.
func (m *Model) burst(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.blocked() {
		if !m.typesText() && (m.showHelp || m.over != nil || m.settings != nil) && onlyMoves(k.Runes) {
			var cmds []tea.Cmd
			for _, r := range k.Runes { // these screens scroll; j and k decide nothing there
				_, c := m.key(runeOf(r))
				cmds = append(cmds, c)
			}
			return m, tea.Batch(cmds...)
		}
		return m.key(k) // whole: a text field takes it, and it matches no key of a question
	}
	var cmds []tea.Cmd
	for i, r := range k.Runes {
		one := runeOf(r)
		_, c := m.key(one)
		cmds = append(cmds, c)
		if key.Matches(one, keyQuit) {
			break
		}
		if m.blocked() {
			if rest := k.Runes[i+1:]; len(rest) > 0 && m.typesText() {
				_, c := m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: rest})
				cmds = append(cmds, c)
			}
			break
		}
	}
	return m, tea.Batch(cmds...)
}

func onlyMoves(rs []rune) bool {
	for _, r := range rs {
		if r != 'j' && r != 'k' {
			return false
		}
	}
	return true
}
