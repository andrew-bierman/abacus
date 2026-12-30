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
	clean := true
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c > 0x7e {
			clean = false
			break
		}
	}
	if clean {
		return redactSecrets(s)
	}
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

// mayContainKeyPrefix is a sound ASCII pre-filter for keyRe (minimum match length 19).
func mayContainKeyPrefix(s string) bool {
	if len(s) < 19 {
		return false
	}
	limit := len(s) - 19
	for i := 0; i <= limit; i++ {
		switch s[i] {
		case 's':
			if s[i+1] == 'k' && (s[i+2] == '-' || s[i+2] == '_') {
				return true
			}
		case 'r':
			if s[i+1] == 'k' && s[i+2] == '_' {
				return true
			}
		case 'g':
			switch s[i+1] {
			case 'h':
				if s[i+3] == '_' {
					return true
				}
			case 'i':
				if strings.HasPrefix(s[i:], "github_pat_") {
					return true
				}
			case 'l':
				if strings.HasPrefix(s[i:], "glpat-") {
					return true
				}
			}
		case 'x':
			if s[i+1] == 'o' && s[i+2] == 'x' && s[i+4] == '-' {
				return true
			}
		case 'A':
			if ((s[i+1] == 'K' || s[i+1] == 'S') && s[i+2] == 'I' && s[i+3] == 'A') ||
				(s[i+1] == 'I' && s[i+2] == 'z' && s[i+3] == 'a') {
				return true
			}
		case 'n':
			if s[i+1] == 'p' && s[i+2] == 'm' && s[i+3] == '_' {
				return true
			}
		case 'p':
			if s[i+1] == 'y' && s[i+2] == 'p' && s[i+3] == 'i' && s[i+4] == '-' {
				return true
			}
		}
	}
	return false
}

// mayContainBearer is a sound pre-filter for bearerRe (minimum match length 18).
// The regexp is case-insensitive over Unicode simple folds (for example U+017F
// folds to s), so any non-ASCII input falls back to the regexp.
func mayContainBearer(s string) bool {
	if len(s) < 18 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return true
		}
	}
	limit := len(s) - 18
	for i := 0; i <= limit; i++ {
		if s[i]|0x20 != 'b' {
			continue
		}
		if s[i+1]|0x20 == 'a' && s[i+2]|0x20 == 's' && s[i+3]|0x20 == 'i' && s[i+4]|0x20 == 'c' {
			return true
		}
		if s[i+1]|0x20 == 'e' && s[i+2]|0x20 == 'a' && s[i+3]|0x20 == 'r' && s[i+4]|0x20 == 'e' && s[i+5]|0x20 == 'r' {
			return true
		}
	}
	return false
}

// mayContainNamedSecret is a sound pre-filter for namedSecretRe / namedRedactRe (min len 18).
func mayContainNamedSecret(s string) bool {
	return len(s) >= 18 && (strings.IndexByte(s, ':') >= 0 || strings.IndexByte(s, '=') >= 0)
}

// redactSecrets replaces key-like substrings in output with fixed text so reports never leak them.
func redactSecrets(s string) string {
	if len(s) < 7 {
		return s
	}
	if mayContainKeyPrefix(s) {
		s = keyRe.ReplaceAllString(s, "[hidden]")
	}
	if strings.Contains(s, "-----BEGIN ") {
		s = privateKeyRe.ReplaceAllString(s, "[hidden]")
	}
	if strings.IndexByte(s, '@') >= 0 && strings.Contains(s, "://") {
		s = urlCredRe.ReplaceAllStringFunc(s, func(m string) string {
			sm := urlCredRe.FindStringSubmatch(m)
			if len(sm) == 2 && !isPlaceholder(sm[1]) {
				return "://[hidden]@"
			}
			return m
		})
	}
	if mayContainBearer(s) {
		s = bearerRe.ReplaceAllStringFunc(s, func(m string) string {
			sm := bearerRe.FindStringSubmatch(m)
			if len(sm) == 2 && looksBearer(sm[1]) {
				return "[hidden]"
			}
			return m
		})
	}
	if mayContainNamedSecret(s) {
		s = namedRedactRe.ReplaceAllStringFunc(s, func(m string) string {
			sm := namedRedactRe.FindStringSubmatch(m)
			if len(sm) == 4 && looksMachine(sm[3]) {
				return sm[1] + sm[2] + "[hidden]"
			}
			return m
		})
	}
	return s
}

type secretHit struct {
	File string
	Line int
	Kind string
}

func scanSecretsData(file string, data []byte) []secretHit {
	s := string(data)
	if strings.IndexByte(s, '\r') >= 0 {
		s = strings.ReplaceAll(s, "\r\n", "\n")
		s = strings.ReplaceAll(s, "\r", "\n")
	}
	var hits []secretHit
	rest := s
	lineNo := 0
	for {
		line, after, hasNL := strings.Cut(rest, "\n")
		lineNo++
		if len(line) >= 7 {
			if strings.Contains(line, "-----BEGIN ") && privateKeyRe.MatchString(line) {
				hits = append(hits, secretHit{File: file, Line: lineNo, Kind: "private-key"})
			}
			if mayContainKeyPrefix(line) && keyRe.MatchString(line) {
				hits = append(hits, secretHit{File: file, Line: lineNo, Kind: "api-key"})
			}
			if strings.IndexByte(line, '@') >= 0 && strings.Contains(line, "://") {
				if sm := urlCredRe.FindStringSubmatch(line); len(sm) == 2 && !isPlaceholder(sm[1]) {
					hits = append(hits, secretHit{File: file, Line: lineNo, Kind: "url-password"})
				}
			}
			if mayContainBearer(line) {
				if sm := bearerRe.FindStringSubmatch(line); len(sm) == 2 && looksBearer(sm[1]) {
					hits = append(hits, secretHit{File: file, Line: lineNo, Kind: "auth-token"})
				}
			}
			if mayContainNamedSecret(line) {
				if sm := namedSecretRe.FindStringSubmatch(line); len(sm) == 3 && looksMachine(sm[2]) {
					hits = append(hits, secretHit{File: file, Line: lineNo, Kind: "named-secret"})
				}
			}
		}
		if !hasNL {
			break
		}
		rest = after
	}
	return hits
}
