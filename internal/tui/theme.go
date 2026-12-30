package tui

import (
	"hash/fnv"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

// Kind is a semantic color role; sections ask for a Kind, never for a color.
type Kind int

const (
	KindOK Kind = iota
	KindWarn
	KindFail
	KindSkip
	KindMuted
	KindAccent
)

// pal is one role's color per background and per terminal depth (truecolor, 256, 16), so a
// 16-color terminal gets real ANSI colors instead of a lossy downgrade.
func pal(lt, l256, l16, dk, d256, d16 string) lipgloss.CompleteAdaptiveColor {
	return lipgloss.CompleteAdaptiveColor{
		Light: lipgloss.CompleteColor{TrueColor: lt, ANSI256: l256, ANSI: l16},
		Dark:  lipgloss.CompleteColor{TrueColor: dk, ANSI256: d256, ANSI: d16},
	}
}

var (
	colOK     = pal("#1a7f37", "28", "2", "#56d364", "78", "10")
	colWarn   = pal("#9a6700", "130", "3", "#e3b341", "179", "11")
	colFail   = pal("#cf222e", "160", "1", "#ff7b72", "203", "9")
	colMuted  = pal("#57606a", "240", "8", "#8b949e", "245", "8")
	colAccent = pal("#0969da", "26", "4", "#58a6ff", "75", "12")
	// colOnBadge is the text color on a filled badge: light text on the darker light-mode
	// fills, dark text on the brighter dark-mode fills.
	colOnBadge = pal("#ffffff", "231", "15", "#0d1117", "233", "0")
	// colSelBG is the cursor row's fill: bright enough to find at a glance (the 16-color dark entry is
	// blue, because black is the terminal's own background there).
	colSelBG = pal("#90c4f0", "153", "7", "#264f78", "24", "4")
)

// colTint are the colors people and machines are tinted with. None is a semantic color (red, amber,
// green, blue) or close to one, so a name is never mistaken for a state. The first two are distinct
// on a 16-color terminal, which is all that profile gets: it has no other neutral hue.
var colTint = []lipgloss.CompleteAdaptiveColor{
	pal("#8250df", "98", "5", "#d2a8ff", "183", "13"),  // purple
	pal("#1b7c83", "23", "6", "#76e3ea", "117", "14"),  // teal
	pal("#bf3989", "162", "5", "#ff9bce", "211", "13"), // magenta
	pal("#5b4fcf", "62", "5", "#aab4ff", "147", "13"),  // lilac
}

func colorFor(k Kind) lipgloss.TerminalColor {
	switch k {
	case KindOK:
		return colOK
	case KindWarn:
		return colWarn
	case KindFail:
		return colFail
	case KindAccent:
		return colAccent
	}
	return colMuted // skip and muted share the quiet color
}

// Theme is the only place styles are defined. Build it from a renderer so the color
// profile (NO_COLOR, 16/256/truecolor) and light/dark background come from one source.
type Theme struct {
	plain bool // no color profile: badges fall back to parentheses
	basic bool // 16-color terminal: bright black can equal the background, so mute with faint
	ascii bool // plain ASCII glyphs for a dumb terminal or a non-UTF-8 locale (see G)
	r     *lipgloss.Renderer

	Selected, Header, Title, Label      lipgloss.Style
	TabActive, TabIdle, TabDim, Divider lipgloss.Style
	// Border frames a panel; BorderFocus frames the focused one.
	Border, BorderFocus lipgloss.Style
}

// NewTheme builds the theme for r. The termenv Ascii profile (NO_COLOR, a dumb terminal or a
// pipe) strips every attribute, so structure never depends on color alone.
func NewTheme(r *lipgloss.Renderer) Theme {
	t := Theme{r: r, plain: r.ColorProfile() == termenv.Ascii, basic: r.ColorProfile() == termenv.ANSI, ascii: asciiWanted(os.Getenv)}
	s := r.NewStyle
	t.Title = s().Bold(true).Foreground(colAccent)
	t.Header = s().Bold(true)
	t.Label = t.muted()
	t.Selected = s().Bold(true).Background(colSelBG)
	t.TabActive = s().Bold(true).Foreground(colOnBadge).Background(colAccent).Padding(0, 1)
	t.TabIdle = s().Padding(0, 1)
	t.TabDim = t.muted().Faint(true).Padding(0, 1)
	t.Divider = t.muted()
	t.Border = t.muted()
	t.BorderFocus = s().Foreground(colAccent)
	return t
}

// muted is the quiet text style: the muted color, or on a 16-color terminal faint text in the
// default foreground (ANSI 8 is often indistinguishable from the background there).
func (t Theme) muted() lipgloss.Style {
	if t.basic {
		return t.r.NewStyle().Faint(true)
	}
	return t.r.NewStyle().Foreground(colMuted)
}

// DefaultTheme follows the process's terminal (and NO_COLOR) via lipgloss's default renderer.
func DefaultTheme() Theme { return NewTheme(lipgloss.DefaultRenderer()) }

// Text colors s with the role's foreground.
func (t Theme) Text(k Kind, s string) string {
	if k == KindMuted || k == KindSkip {
		return t.muted().Render(s)
	}
	return t.r.NewStyle().Foreground(colorFor(k)).Render(s)
}

// BoldText colors s bold with the role's foreground.
func (t Theme) BoldText(k Kind, s string) string {
	if t.plain {
		return s
	}
	if k == KindMuted || k == KindSkip {
		return t.muted().Bold(true).Render(s)
	}
	return t.r.NewStyle().Bold(true).Foreground(colorFor(k)).Render(s)
}

// Tint colors s by key, so one name (an agent, a channel, a machine) has one color on every tab.
// Without color it is s unchanged.
func (t Theme) Tint(key, s string) string {
	if t.plain {
		return s
	}
	n := len(colTint)
	if t.basic {
		n = 2
	}
	h := fnv.New32a()
	h.Write([]byte(key))
	return t.r.NewStyle().Foreground(colTint[h.Sum32()%uint32(n)]).Render(s)
}

// Section is a heading inside a panel: bold and accent colored.
func (t Theme) Section(s string) string {
	return t.r.NewStyle().Bold(true).Foreground(colAccent).Render(s)
}

// Badge is a filled pill; without color it is "(text)" so it stays distinguishable.
func (t Theme) Badge(k Kind, text string) string {
	if t.plain {
		return "(" + text + ")"
	}
	return t.r.NewStyle().Bold(true).Foreground(colOnBadge).Background(colorFor(k)).Padding(0, 1).Render(text)
}

// HelpStyles styles bubbles' help bar from the theme.
func (t Theme) HelpStyles() help.Styles {
	key := t.r.NewStyle().Foreground(colAccent)
	desc := t.muted()
	sep := t.muted().Faint(true)
	return help.Styles{
		Ellipsis: sep, ShortKey: key, ShortDesc: desc, ShortSeparator: sep,
		FullKey: key, FullDesc: desc, FullSeparator: sep,
	}
}

// Key styles a key name in the help overlay.
func (t Theme) Key(s string) string { return t.r.NewStyle().Foreground(colAccent).Render(s) }

// ActiveTab renders the selected tab; without color it is bracketed so the selection is
// still visible.
func (t Theme) ActiveTab(name string) string {
	if t.plain {
		return t.TabActive.Render("[" + name + "]")
	}
	return t.TabActive.Render(name)
}

// asciiGlyphs maps each Unicode glyph the TUI draws to its plain stand-in. Every value is one
// terminal cell, except "<>" (two) and "..." (three) where the glyph has no one-cell match.
var asciiGlyphs = map[string]string{
	"╭": "+", "╮": "+", "╰": "+", "╯": "+", "│": "|", "─": "-",
	"○": "o", "◐": "@", "●": "*", "◇": "<>", "■": "x",
	"▰": "#", "▱": "-", "↻": "~", "⊘": "!", "→": ">", "↑": "^",
	"▒": ":", "█": "=", "▓": "%", "░": ".", "·": ",", "…": "...", "×": "x",
	"▸": ">", "▾": "v", "▹": ">", "├": "+", "└": "+", "┃": "|", "═": "=",
	"┌": "+", "┐": "+", "┘": "+", "┬": "+", "┴": "+", "┼": "+",
	"◌": ".", "▏": "|", "•": "*", "◆": "*", "↓": "v", "↕": "^", "‹": "<", "›": ">", "━": "-", "║": "|", "╔": "+", "╗": "+", "╚": "+", "╝": "+", "╤": "+", "╧": "+",
	"┤": "+", "—": "-", "“": "\"", "”": "\"", "←": "<", "┏": "+", "┓": "+", "┗": "+", "┛": "+", "┳": "+", "┻": "+", "▁": "_", "▂": ".", "▃": "-", "▄": "=", "▅": "+", "▆": "*", "▇": "#",
}

// G returns the glyph g as this theme draws it: g itself, or its ASCII stand-in when t.ascii.
// Glyphs not in the table are returned unchanged.
func (t Theme) G(g string) string {
	if !t.ascii {
		return g
	}
	if a, ok := asciiGlyphs[g]; ok {
		return a
	}
	return g
}

// G1 is G for a glyph that sits in a column measured as one cell: the two-cell stand-ins fall
// back to one cell, so the column keeps the width of its Unicode form.
func (t Theme) G1(g string) string {
	if t.ascii && g == "◇" {
		return "."
	}
	if t.ascii && g == "…" {
		return "~"
	}
	return t.G(g)
}

// Trunc is trunc with this theme's one-cell ellipsis, so a cut line keeps its Unicode width.
func (t Theme) Trunc(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if surelyFits(s, w) {
		return s
	}
	return ansi.Truncate(s, w, t.G1("…"))
}

// surelyFits is a quick yes for a line that is w cells or less; false means it has to be measured. Every
// line of a frame passes through Trunc at least once more after it was laid out, and measuring grapheme
// by grapheme was the largest cost of the shell. It counts high, never low: a color sequence is no cells,
// ASCII and the frame and state glyphs are one, and anything else counts as two.
func surelyFits(s string, w int) bool {
	if len(s) <= w { // at most a cell per byte
		return true
	}
	n := 0
	for i := 0; i < len(s) && n <= w; {
		c := s[i]
		switch {
		case c == '\x1b':
			if i+1 >= len(s) || s[i+1] != '[' {
				return false
			}
			for i += 2; i < len(s) && (s[i] == ';' || s[i] >= '0' && s[i] <= '9'); i++ {
			}
			if i >= len(s) || s[i] != 'm' {
				return false
			}
			i++
		case c < utf8.RuneSelf:
			n++
			i++
		default:
			r, size := utf8.DecodeRuneInString(s[i:])
			n++
			if !oneCell(r) {
				n++
			}
			i += size
		}
	}
	return n <= w
}

const spacePad = "                                                                                                                                                                                                                                                                " // 256 spaces

func spaces(n int) string {
	if n <= 0 {
		return ""
	}
	if n <= len(spacePad) {
		return spacePad[:n]
	}
	return strings.Repeat(" ", n)
}

func writeSpaces(b *strings.Builder, n int) {
	for n > len(spacePad) {
		b.WriteString(spacePad)
		n -= len(spacePad)
	}
	if n > 0 {
		b.WriteString(spacePad[:n])
	}
}

// oneCellStrict is the verified allowlist of 1-cell TUI graphic glyphs (no combining marks,
// zero-width joiners, variation selectors, or East Asian wide runes).
func oneCellStrict(r rune) bool {
	switch {
	case r >= '─' && r <= '▟': // Box Drawing + Block Elements (U+2500..U+259F)
		return true
	case r == '·' || r == '×' || r == '…' || r == '•' || r == '—' || r == '“' || r == '”' || r == '‹' || r == '›':
		return true
	case r == '○' || r == '◐' || r == '●' || r == '◇' || r == '■' || r == '◆' || r == '◌' || r == '▰' || r == '▱' || r == '▸' || r == '▾' || r == '▹':
		return true
	case r == '⊘' || r == '→' || r == '↑' || r == '↓' || r == '←' || r == '↕' || r == '↻':
		return true
	}
	return false
}

// displayWidth returns lipgloss.Width(s) with a zero-allocation fast path for single-line strings
// composed of printable ASCII, SGR color sequences (\x1b[...m), and verified 1-cell TUI glyphs.
// Any control rune, newline, non-SGR escape, combining mark, wide rune, or emoji falls back to
// lipgloss.Width.
func displayWidth(s string) int {
	n := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c >= ' ' && c <= '~' {
			n++
			i++
			continue
		}
		if c == '\x1b' {
			if i+1 >= len(s) || s[i+1] != '[' {
				return lipgloss.Width(s)
			}
			j := i + 2
			for j < len(s) && ((s[j] >= '0' && s[j] <= '9') || s[j] == ';' || s[j] == ':') {
				j++
			}
			if j >= len(s) || s[j] != 'm' {
				return lipgloss.Width(s)
			}
			i = j + 1
			continue
		}
		if c < utf8.RuneSelf {
			return lipgloss.Width(s)
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if !oneCellStrict(r) {
			return lipgloss.Width(s)
		}
		n++
		i += size
	}
	return n
}

// oneCell is the box, block and circle glyphs the panels and lists are drawn with.
func oneCell(r rune) bool { return r >= '─' && r <= '▟' || r >= '○' && r <= '◓' }

// fitTo is Trunc and then padTo, measuring a line that already fits once instead of twice.
func (t Theme) fitTo(s string, w int) string {
	if n := displayWidth(s); n <= w {
		if n == w {
			return s
		}
		return s + spaces(w-n)
	}
	return padTo(t.Trunc(s, w), w)
}

// GS is G over every glyph in s, for a line built from several glyphs and words.
func (t Theme) GS(s string) string {
	if !t.ascii {
		return s
	}
	hasNonASCII := false
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			hasNonASCII = true
			break
		}
	}
	if !hasNonASCII {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < utf8.RuneSelf {
			b.WriteByte(byte(r))
			continue
		}
		if a, ok := asciiGlyphs[string(r)]; ok {
			b.WriteString(a)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Sep is s with each " · " separator core wrote (a joined meta line, the header context) in this
// theme's form. Other text is left alone: it may be the user's own.
func (t Theme) Sep(s string) string {
	if !t.ascii {
		return s
	}
	return strings.ReplaceAll(s, " · ", " "+t.G("·")+" ")
}

// Ell is s with each "…" a cut-off mark from core or a store (a clipped title, snippet or error
// echo) in this theme's one-cell form, so it keeps its width.
func (t Theme) Ell(s string) string {
	if !t.ascii {
		return s
	}
	return strings.ReplaceAll(s, "…", t.G1("…"))
}

// WithASCII returns the theme with ASCII glyphs forced on or off, whatever the environment says.
func (t Theme) WithASCII(on bool) Theme {
	t.ascii = on
	return t
}
