package core

import (
	"os"
	"regexp"
)

var viaUnsafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// ActionVia is the audit label an action carries to the backend: abacus:<front end>@<machine>. It names
// nobody and grants nothing.
func ActionVia(front string) string {
	h, _ := os.Hostname()
	if h = viaUnsafe.ReplaceAllString(h, "-"); h == "" {
		h = "unknown"
	}
	return "abacus:" + front + "@" + h[:min(len(h), 64)]
}
