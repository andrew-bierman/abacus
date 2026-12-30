package core

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// invisible reports characters that print as nothing or reorder what is around them: every
// format character (Unicode category Cf: bidi overrides and isolates, zero-width space, joiners
// including ZWJ so a ZWJ emoji sequence degrades to its parts, word joiner, soft hyphen, BOM,
// tag characters) plus the combining grapheme joiner and the Hangul fillers that render blank.
func invisible(r rune) bool {
	switch r {
	case 0x034f, 0x115f, 0x1160, 0x3164, 0xffa0:
		return true
	}
	return unicode.Is(unicode.Cf, r)
}

// isCleanASCII reports whether every byte of s is printable ASCII (0x20..0x7e).
func isCleanASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] >= 0x7f {
			return false
		}
	}
	return true
}

// isCleanASCIIText reports whether every byte of s is printable ASCII or LF ('\n').
func isCleanASCIIText(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if (b < 0x20 && b != '\n') || b >= 0x7f {
			return false
		}
	}
	return true
}

// Sanitize makes text from outside abacus (tracker titles, daemon messages, tool output)
// safe to print: tab, newline and carriage return become spaces and every other control
// rune, including C1 controls such as CSI, is dropped (as are bidi and zero-width characters), so a hostile title cannot move the
// cursor, rewrite the screen or set the terminal title.
func Sanitize(s string) string {
	// Zero-alloc ASCII fast path covers the overwhelming majority of IDs, titles, hosts, and labels.
	if isCleanASCII(s) {
		return s
	}
	// Secondary fast path: valid non-ASCII UTF-8 with no control or invisible runes is returned as is.
	if utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || invisible(r) }) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			b.WriteByte(' ')
		case unicode.IsControl(r), invisible(r):
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// SanitizeText is Sanitize for stored message text: line breaks are kept (CRLF and CR become
// LF) so the data keeps its shape, tabs become spaces, and every other control and invisible
// rune is dropped. Renderers flatten or wrap per line.
func SanitizeText(s string) string {
	// Zero-alloc ASCII fast path for clean multiline notes and descriptions.
	if isCleanASCIIText(s) {
		return s
	}
	// Secondary fast path: valid non-ASCII UTF-8 whose only control rune is LF is already clean.
	if utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return r != '\n' && (unicode.IsControl(r) || invisible(r)) }) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] < utf8.RuneSelf {
			c := s[i]
			switch {
			case c == '\r':
				b.WriteByte('\n')
				if i+1 < len(s) && s[i+1] == '\n' {
					i += 2
					continue
				}
			case c == '\n':
				b.WriteByte('\n')
			case c == '\t':
				b.WriteByte(' ')
			case c >= 0x20 && c < 0x7f:
				b.WriteByte(c)
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if unicode.IsControl(r) || invisible(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
