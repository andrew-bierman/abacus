package tui

import "strings"

// asciiWanted reports whether the TUI should draw plain ASCII glyphs. ABACUS_ASCII=1 forces it on
// and ABACUS_ASCII=0 forces it off. Otherwise it is on for TERM=dumb, and for a locale that is set
// and has no UTF-8 (C, POSIX, or any other non-UTF-8 name). An unset locale is not ASCII unless
// TERM is dumb: many launchers start with no LANG at all, and that is not a signal of a plain
// terminal. The first non-empty of LC_ALL, LC_CTYPE and LANG is the effective locale.
func asciiWanted(env func(string) string) bool {
	switch env("ABACUS_ASCII") {
	case "1":
		return true
	case "0":
		return false
	}
	if env("TERM") == "dumb" {
		return true
	}
	loc := ""
	for _, k := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if v := env(k); v != "" {
			loc = strings.ToUpper(v)
			break
		}
	}
	return loc != "" && !strings.Contains(loc, "UTF-8") && !strings.Contains(loc, "UTF8")
}
