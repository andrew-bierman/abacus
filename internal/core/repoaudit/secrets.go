package repoaudit

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Secret detectors are intentionally narrow enough not to flag prose, and every output
// path runs cleanText so a detected value is never echoed back in a report.
var (
	keyRe            = regexp.MustCompile(`(?:sk-[A-Za-z0-9_-]{16,}|sk_(?:live|test)_[A-Za-z0-9]{16,}|rk_(?:live|test)_[A-Za-z0-9]{16,}|gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,}|xox[abprs]-[A-Za-z0-9-]{16,}|(?:AKIA|ASIA)[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{30,}|glpat-[A-Za-z0-9_-]{16,}|npm_[A-Za-z0-9]{30,}|pypi-[A-Za-z0-9_-]{30,})`)
	privateKeyRe     = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)
	urlCredRe        = regexp.MustCompile(`://[^/\s:@]+:([^@\s/]+)@`)
	bearerRe         = regexp.MustCompile(`(?i)\b(?:bearer|basic)\s+([A-Za-z0-9._~+/=-]{12,})`)
	namedSecretRe    = regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|auth[_-]?token|secret[_-]?key|client[_-]?secret|token|secret|password|passwd)\b\s*[:=]\s*["']?([A-Za-z0-9_\-./+=]{12,})`)
	namedRedactRe    = regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|auth[_-]?token|secret[_-]?key|client[_-]?secret|token|secret|password|passwd)\b(\s*[:=]\s*)["']?([A-Za-z0-9_\-./+=]{12,})`)
	placeholderWords = []string{"example", "placeholder", "changeme", "your-", "your_", "<", ">", "${", "{{", "xxxxxx", "redacted", "[hidden]", "dummy"}
)

func isPlaceholder(s string) bool {
	l := strings.ToLower(strings.TrimSpace(s))
	if l == "" || l == "null" || l == "none" || l == "true" || l == "false" {
		return true
	}
	for _, w := range placeholderWords {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

func looksMachine(s string) bool {
	if len(s) < 12 || isPlaceholder(s) {
		return false
	}
	hasDigit, hasLetter := false, false
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			hasDigit = true
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
			hasLetter = true
		}
	}
	if hasDigit && hasLetter {
		return true
	}
	return len(s) >= 24
}

func looksBearer(s string) bool {
	if isPlaceholder(s) || len(s) < 12 {
		return false
	}
	return looksMachine(s) || len(s) >= 16
}

// cleanText makes any string safe for one line of text or a JSON value: controls and bidi
// characters become spaces, then secret-looking substrings are hidden.
func cleanText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s)
		s = s[n:]
		if r == utf8.RuneError && n == 1 {
			b.WriteByte(' ')
			continue
		}
		if r == '\n' || r == '\r' || r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if unicode.IsControl(r) || isInvisible(r) {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	return redactSecrets(b.String())
}

func isInvisible(r rune) bool {
	switch {
	case r >= 0x200B && r <= 0x200F, r >= 0x202A && r <= 0x202E,
		r >= 0x2060 && r <= 0x2069, r == 0xFEFF, r == 0x00AD:
		return true
	}
	return false
}

// redactSecrets replaces key-like substrings in output with fixed text so reports never leak them.
func redactSecrets(s string) string {
	s = keyRe.ReplaceAllString(s, "[hidden]")
	s = privateKeyRe.ReplaceAllString(s, "[hidden]")
	s = urlCredRe.ReplaceAllStringFunc(s, func(m string) string {
		sm := urlCredRe.FindStringSubmatch(m)
		if len(sm) == 2 && !isPlaceholder(sm[1]) {
			return "://[hidden]@"
		}
		return m
	})
	s = bearerRe.ReplaceAllStringFunc(s, func(m string) string {
		sm := bearerRe.FindStringSubmatch(m)
		if len(sm) == 2 && looksBearer(sm[1]) {
			return "[hidden]"
		}
		return m
	})
	s = namedRedactRe.ReplaceAllStringFunc(s, func(m string) string {
		sm := namedRedactRe.FindStringSubmatch(m)
		if len(sm) == 4 && looksMachine(sm[3]) {
			return sm[1] + sm[2] + "[hidden]"
		}
		return m
	})
	return s
}

type secretHit struct {
	File string
	Line int
	Kind string
}

func scanSecretsData(file string, data []byte) []secretHit {
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	var hits []secretHit
	for i, line := range lines {
		if line == "" {
			continue
		}
		add := func(kind string) {
			hits = append(hits, secretHit{File: file, Line: i + 1, Kind: kind})
		}
		if privateKeyRe.MatchString(line) {
			add("private-key")
		}
		if keyRe.MatchString(line) {
			add("api-key")
		}
		if sm := urlCredRe.FindStringSubmatch(line); len(sm) == 2 && !isPlaceholder(sm[1]) {
			add("url-password")
		}
		if sm := bearerRe.FindStringSubmatch(line); len(sm) == 2 && looksBearer(sm[1]) {
			add("auth-token")
		}
		if sm := namedSecretRe.FindStringSubmatch(line); len(sm) == 3 && looksMachine(sm[2]) {
			add("named-secret")
		}
	}
	return hits
}
