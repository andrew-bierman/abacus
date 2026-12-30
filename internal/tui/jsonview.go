package tui

import (
	"bytes"
	"strings"

	"github.com/andrew-bierman/abacus/internal/core"
)

// maxJSONBytes bounds the JSON the panel formats: a huge item is cut there, with a line saying the
// command line prints all of it.
const maxJSONBytes = 256 << 10

// jsonLines is the typed JSON of a report, the text `--json` prints (core.ReportJSON, the same
// function), as lines wrapped to the panel's width. Each line passes the sanitizer again: JSON
// escapes control characters, but invisible format characters are valid inside a JSON string.
func jsonLines(th Theme, report any) func(w int) []string {
	var text string // formatted once: a resize only re-wraps it
	var err error
	cut := false
	done := false
	lastW := -1
	var cached []string
	return func(w int) []string {
		if !done {
			var b []byte
			b, err = core.ReportJSON(report)
			if cut = len(b) > maxJSONBytes; cut {
				b = b[:maxJSONBytes]
			}
			if err == nil {
				text = string(bytes.TrimRight(b, "\n"))
			}
			done = true
		}
		if err != nil {
			return []string{"could not format this item as JSON"}
		}
		if lastW == w && cached != nil {
			return cached
		}
		out := make([]string, 0, strings.Count(text, "\n")+2)
		rem := text
		for {
			ln, rest, more := strings.Cut(rem, "\n")
			out = append(out, wrap(san(ln), w)...)
			if !more {
				break
			}
			rem = rest
		}
		if cut {
			out = append(out, th.GS("… cut here: the item is larger than this panel shows (abacus tasks show ID --json prints all of it)"))
		}
		lastW, cached = w, out
		return out
	}
}
