package tui

import (
	"os"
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

// asciiScreens are the rendered views the ASCII property is checked on, at the size the goldens use.
func asciiScreens(t *testing.T, th Theme) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, name := range []string{"Board", "Tasks", "Agents"} {
		m := sized(load(t, th, nil), 100, 30)
		m = press(m, map[string]string{"Board": "1", "Tasks": "2", "Agents": "5"}[name])
		for _, tb := range m.(*Model).tabs {
			if tb.name == name {
				out[name] = tb.sec.View()
			}
		}
	}
	out["Panel"] = strings.Join(panel(th, "Demo", []string{"open 3 ready 2", th.GS("○ open ◐ active")}, 40, 6, true), "\n")
	return out
}

// TestAsciiOnlyOutput is the property: with ASCII on, no screen draws a byte outside 7-bit ASCII.
func TestAsciiOnlyOutput(t *testing.T) {
	th := NewTheme(rendererFor(termenv.Ascii, true)).WithASCII(true)
	for name, view := range asciiScreens(t, th) {
		for i, l := range strings.Split(view, "\n") {
			for j := 0; j < len(l); j++ {
				if l[j] >= 0x80 {
					t.Errorf("%s line %d has a non-ASCII byte in %q", name, i, l)
					break
				}
			}
		}
	}
}

// TestAsciiKeepsAlignment: each line of the ASCII render is as wide as the same line of the Unicode
// render, so columns and frames still line up.
func TestAsciiKeepsAlignment(t *testing.T) {
	plain := NewTheme(rendererFor(termenv.Ascii, true))
	uni, asc := asciiScreens(t, plain.WithASCII(false)), asciiScreens(t, plain.WithASCII(true))
	for name := range uni {
		ul, al := strings.Split(uni[name], "\n"), strings.Split(asc[name], "\n")
		if len(ul) != len(al) {
			t.Fatalf("%s: %d lines in Unicode, %d in ASCII", name, len(ul), len(al))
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
