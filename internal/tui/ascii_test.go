package tui

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// The developer's own ABACUS_ASCII must not change the Unicode goldens: the tests pin it off, and
// the ASCII tests turn it on explicitly with WithASCII or t.Setenv.
func init() { os.Setenv("ABACUS_ASCII", "0") }

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// TestAsciiWanted pins the environment rule: an unset locale is not ASCII unless TERM is dumb.
func TestAsciiWanted(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"TERM=dumb wins over a UTF-8 locale", map[string]string{"TERM": "dumb", "LANG": "en_US.UTF-8"}, true},
		{"LANG=C is ASCII", map[string]string{"LANG": "C", "TERM": "xterm-256color"}, true},
		{"LC_ALL=POSIX is ASCII", map[string]string{"LC_ALL": "POSIX"}, true},
		{"LANG=en_US.UTF-8 is Unicode", map[string]string{"LANG": "en_US.UTF-8"}, false},
		{"utf8 without a dash is Unicode", map[string]string{"LANG": "en_US.utf8"}, false},
		{"LC_ALL=C overrides LANG=en_US.UTF-8", map[string]string{"LC_ALL": "C", "LANG": "en_US.UTF-8"}, true},
		{"LC_CTYPE beats LANG", map[string]string{"LC_CTYPE": "en_US.UTF-8", "LANG": "C"}, false},
		{"no locale at all, a normal TERM: Unicode", map[string]string{"TERM": "xterm-256color"}, false},
		{"no locale at all, TERM=dumb: ASCII", map[string]string{"TERM": "dumb"}, true},
		{"ABACUS_ASCII=1 forces ASCII on a UTF-8 terminal", map[string]string{"ABACUS_ASCII": "1", "LANG": "en_US.UTF-8"}, true},
		{"ABACUS_ASCII=0 forces Unicode on a dumb terminal", map[string]string{"ABACUS_ASCII": "0", "TERM": "dumb"}, false},
		{"ABACUS_ASCII=0 forces Unicode under LANG=C", map[string]string{"ABACUS_ASCII": "0", "LANG": "C"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := asciiWanted(envOf(c.env)); got != c.want {
				t.Fatalf("asciiWanted(%v) = %v, want %v", c.env, got, c.want)
			}
		})
	}
}

func TestNewThemeReadsTheEnvironment(t *testing.T) {
	t.Setenv("ABACUS_ASCII", "1")
	if !NewTheme(rendererFor(termenv.TrueColor, true)).ascii {
		t.Fatal("ABACUS_ASCII=1 must reach NewTheme")
	}
	if NewTheme(rendererFor(termenv.TrueColor, true)).WithASCII(false).G("○") != "○" {
		t.Fatal("WithASCII(false) must keep Unicode whatever the environment says")
	}
}

// asciiSizes are the sizes the ASCII property is checked at: the standard grid corners and a roomy one.
var asciiSizes = [][2]int{{40, 12}, {80, 24}, {100, 30}, {140, 40}}

// asciiScreens renders every golden scenario (all tabs, views, overlays, forms, search, help, the
// Doctor panel) and the monitor, plus a bare panel, in th at asciiSizes, keyed by name and size.
func asciiScreens(t *testing.T, on bool) map[string]string {
	t.Helper()
	glyphASCII = on
	defer func() { glyphASCII = false }()
	th := asciiTheme()
	out := map[string]string{}
	for _, sc := range scenarios() {
		for _, sz := range asciiSizes {
			out[fmt.Sprintf("%s %dx%d", sc.name, sz[0], sz[1])] = render(t, sc, th, sz[0], sz[1])
		}
	}
	for _, c := range graphScenarios() {
		for _, sz := range [][2]int{{100, 32}, {80, 24}, {60, 24}} {
			snap := graphSnap(t, "graph-export-edges.jsonl")
			if c.snap != nil {
				snap = c.snap(t)
			}
			m := sized(graphShell(t, th, snap), sz[0], sz[1])
			for _, k := range c.keys {
				m = press(m, k)
			}
			out[fmt.Sprintf("%s %dx%d", c.name, sz[0], sz[1])] = m.View()
		}
	}
	for _, sz := range monitorGoldenSizes {
		out[fmt.Sprintf("monitor %dx%d", sz[0], sz[1])] = monitorView{th: th, theme: "mono", rep: fixtureAgents(), now: monitorNow, readAt: monitorNow,
			cpu: []float64{10, 20, 35, 80, 95, 40, 38}, sel: 2, top: new(int), w: sz[0], h: sz[1]}.render()
	}
	out["panel"] = strings.Join(panel(th, "Demo", []string{"open 3 ready 2", th.GS("○ open ◐ active")}, 40, 6, true), "\n")
	return out
}

// TestAsciiOnlyOutput is the property: with ASCII on, no screen draws a glyph of ours outside 7-bit
// ASCII. The user's own text keeps its Unicode: the hostile and wide-rune scenarios are all of it, and
// the graph fixture has one task titled in Japanese with an em dash.
func TestAsciiOnlyOutput(t *testing.T) {
	for name, view := range asciiScreens(t, true) {
		if strings.Contains(name, "hostile") || strings.Contains(name, "wide-runes") {
			continue
		}
		if strings.HasPrefix(name, "tasks-graph-") {
			view = strings.NewReplacer("日本語のとても長いタイトルがここにあります — ", "").Replace(view)
		}
		for i, l := range strings.Split(view, "\n") {
			for _, r := range l {
				if r >= 0x80 && !(strings.HasPrefix(name, "tasks-graph-") && r >= 0x2e80) {
					t.Errorf("%s line %d has %q (U+%04X) in %q", name, i, r, r, l)
					break
				}
			}
		}
	}
}

// TestAsciiKeepsAlignment: each line of the ASCII render is as wide as the same line of the Unicode
// render, so columns and frames still line up.
func TestAsciiKeepsAlignment(t *testing.T) {
	uni, asc := asciiScreens(t, false), asciiScreens(t, true)
	for name := range uni {
		ul, al := strings.Split(uni[name], "\n"), strings.Split(asc[name], "\n")
		if len(ul) != len(al) {
			t.Errorf("%s: %d lines in Unicode, %d in ASCII", name, len(ul), len(al))
			continue
		}
		for i := range ul {
			if w, aw := lipgloss.Width(ul[i]), lipgloss.Width(al[i]); w != aw {
				t.Errorf("%s line %d: Unicode %d cells, ASCII %d: %q", name, i, w, aw, al[i])
			}
		}
	}
}

// TestAsciiGlyphsAreOneCellExceptTheTwoWide: each stand-in is one cell, except the two named
// exceptions, so a glyph swapped in a column keeps the column's width.
func TestAsciiGlyphsAreOneCellExceptTheTwoWide(t *testing.T) {
	for g, a := range asciiGlyphs {
		want := 1
		switch g {
		case "◇":
			want = 2
		case "…":
			want = 3
		}
		if len(a) != want {
			t.Errorf("%s -> %q is %d cells, want %d", g, a, len(a), want)
		}
	}
}

// glyphGoldens are the screens whose plain-ASCII-glyph render is pinned at 100x30: what a dumb terminal
// or a non-UTF-8 locale shows. (The .ascii goldens are the no-color render with Unicode glyphs.)
var glyphGoldens = []string{"tasks", "board", "agents"}

func glyphGoldenFile(name string) string { return name + ".glyph-ascii.golden" }

func TestGoldenGlyphASCII(t *testing.T) {
	glyphASCII = true
	defer func() { glyphASCII = false }()
	th := asciiTheme()
	for _, sc := range scenarios() {
		if !slices.Contains(glyphGoldens, sc.name) {
			continue
		}
		out := render(t, sc, th, 100, 30)
		var lines []string
		for _, l := range strings.Split(out, "\n") {
			lines = append(lines, strings.TrimRight(l, " "))
		}
		checkGolden(t, glyphGoldenFile(sc.name), "=== 100x30 ===\n"+strings.Join(lines, "\n")+"\n", len(invariantErrs(sc, out, 100, 30)) == 0)
	}
}

// TestMonitorHonorsTheSwitch: the monitor builds its own theme (auto, basic, mono) and `monitor --once`
// prints a snapshot; both follow ABACUS_ASCII like the tabs do.
func TestMonitorHonorsTheSwitch(t *testing.T) {
	for _, on := range []string{"1", "0"} {
		t.Setenv("ABACUS_ASCII", on)
		for _, name := range MonitorThemes {
			if got := monitorTheme(name).ascii; got != (on == "1") {
				t.Errorf("ABACUS_ASCII=%s: monitorTheme(%q).ascii = %v", on, name, got)
			}
		}
		snap := MonitorSnapshot(fixtureAgents(), 100, 30, monitorNow)
		if ascii := !strings.ContainsFunc(snap, func(r rune) bool { return r >= 0x80 }); ascii != (on == "1") {
			t.Errorf("ABACUS_ASCII=%s: --once snapshot ASCII-only = %v\n%s", on, ascii, snap)
		}
	}
}
