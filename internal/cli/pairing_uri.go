package cli

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/andrew-bierman/abacus/internal/brand"
	"github.com/andrew-bierman/abacus/internal/core"
)

// Pairing URI codec for `abacus://pair` QR codes.
//
// A pairing URI carries everything a scanner needs to join a host without
// typing: the display host name, the endpoint URL, an optional one-time
// bearer token, and the probe names the host advertises. The token is a
// secret, so every human-facing rendering goes through RedactedString (or
// String, which is the same) and never shows the token value.
//
// Canonical form (fixed key order, QueryEscape-encoded values):
//
//	abacus://pair?v=1&host=<host>&url=<endpoint>[&token=<token>][&probes=<a,b,c>]
//
// The 271-byte cap matches the largest QR payload RenderPairingQR accepts
// (version 10, ECC L, byte mode), so an encoded URI always scans.

const (
	// PairingURIVersion is the only supported `v` value.
	PairingURIVersion = 1
	// MaxPairingURILength is the QR byte-mode capacity at version 10, ECC L.
	MaxPairingURILength = 271
	maxPairingHostLen   = 64
	maxPairingTokenLen  = 512
	maxPairingProbes    = 32
	maxPairingProbeLen  = 64
)

// PairingURI is a parsed `abacus://pair` URI.
type PairingURI struct {
	Version int      // always PairingURIVersion
	Host    string   // display name of the host being paired
	URL     string   // endpoint URL, e.g. https://macmini.tailnet.ts.net:8443
	Token   string   // optional bearer token (secret: never log it raw)
	Probes  []string // advertised probe names, in declaration order
}

// Encode builds the canonical `abacus://pair` URI for p, validating every
// field first. The returned string is safe to render as a QR code.
func (p PairingURI) Encode() (string, error) {
	if err := p.validate(); err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("abacus://pair?v=")
	b.WriteString(strconv.Itoa(PairingURIVersion))
	b.WriteString("&host=")
	b.WriteString(url.QueryEscape(p.Host))
	b.WriteString("&url=")
	b.WriteString(url.QueryEscape(p.URL))
	if p.Token != "" {
		b.WriteString("&token=")
		b.WriteString(url.QueryEscape(p.Token))
	}
	if len(p.Probes) > 0 {
		b.WriteString("&probes=")
		b.WriteString(url.QueryEscape(strings.Join(p.Probes, ",")))
	}
	if len(b.String()) > MaxPairingURILength {
		return "", fmt.Errorf("pairing URI exceeds %d bytes for QR scannability (got %d)", MaxPairingURILength, len(b.String()))
	}
	return b.String(), nil
}

// ParsePairingURI strictly parses and validates an `abacus://pair` URI.
// Anything a scanner might produce that is not exactly the canonical shape
// (wrong scheme, extra path, userinfo, fragment, duplicate or unknown
// keys, control/invisible characters, SSRF-risky endpoint) is rejected.
func ParsePairingURI(raw string) (PairingURI, error) {
	var p PairingURI
	if len(raw) > MaxPairingURILength {
		return p, fmt.Errorf("pairing URI exceeds %d bytes for QR scannability (got %d)", MaxPairingURILength, len(raw))
	}
	if err := checkPairingClean(raw); err != nil {
		return p, err
	}
	u, err := url.Parse(raw)
	if err != nil {
		return p, fmt.Errorf("invalid pairing URI: %w", err)
	}
	if !strings.EqualFold(u.Scheme, brand.Name) {
		return p, fmt.Errorf("pairing URI scheme must be %q, got %q", brand.Name, u.Scheme)
	}
	if !strings.EqualFold(u.Host, "pair") {
		return p, fmt.Errorf("pairing URI host must be %q, got %q", "pair", u.Host)
	}
	if u.Path != "" || u.Fragment != "" || u.User != nil || u.Opaque != "" {
		return p, errors.New("pairing URI must have no path, fragment, userinfo, or opaque part")
	}
	// ParseQuery silently drops malformed pairs; reject them first so a
	// truncated or hand-edited URI cannot lose a field unnoticed.
	seen := make(map[string]bool)
	for _, pair := range strings.Split(u.RawQuery, "&") {
		if pair == "" {
			return p, errors.New("pairing URI has an empty query parameter")
		}
		key, _, ok := strings.Cut(pair, "=")
		if !ok {
			return p, fmt.Errorf("pairing URI parameter %q has no value", key)
		}
		if seen[key] {
			return p, fmt.Errorf("pairing URI parameter %q appears more than once", key)
		}
		seen[key] = true
		switch key {
		case "v", "host", "url", "token", "probes":
		default:
			return p, fmt.Errorf("pairing URI has unknown parameter %q", key)
		}
	}
	q := u.Query()
	if !seen["v"] {
		return p, errors.New("pairing URI is missing required parameter v")
	}
	// The raw value must be exactly "1": "01", "%2B1" and "1.0" all
	// decode to something Atoi would accept, but none is the canonical form.
	for _, pair := range strings.Split(u.RawQuery, "&") {
		if key, val, ok := strings.Cut(pair, "="); ok && key == "v" && val != "1" {
			return p, fmt.Errorf("unsupported pairing URI version %q (expected %d)", q.Get("v"), PairingURIVersion)
		}
	}
	p.Version = PairingURIVersion
	for _, key := range []string{"host", "url", "token", "probes"} {
		if seen[key] && q.Get(key) == "" {
			return p, fmt.Errorf("pairing URI parameter %q must not be empty", key)
		}
	}
	p.Host = q.Get("host")
	p.URL = q.Get("url")
	p.Token = q.Get("token")
	if rawProbes := q.Get("probes"); rawProbes != "" {
		for _, name := range strings.Split(rawProbes, ",") {
			if name == "" {
				return p, errors.New("pairing URI probes list contains an empty name")
			}
			p.Probes = append(p.Probes, name)
		}
	}
	if err := p.validate(); err != nil {
		return PairingURI{}, err
	}
	return p, nil
}

// RedactedString renders the canonical URI with the bearer token replaced
// by "***". Use it for logs, diagnostics, and terminal output; the token
// must only ever appear in the QR payload itself.
func (p PairingURI) RedactedString() string {
	redacted := p
	redacted.Token = "***"
	encoded, err := redacted.Encode()
	if err != nil {
		// A redacted rendering must never fail to print: fall back to a
		// sanitized summary rather than leaking the raw token via an error.
		return fmt.Sprintf("abacus://pair?v=%d&host=%s&url=%s&token=***", PairingURIVersion, core.Sanitize(p.Host), core.Sanitize(p.URL))
	}
	return encoded
}

// String is RedactedString, so fmt printing a PairingURI never leaks the token.
func (p PairingURI) String() string { return p.RedactedString() }

func (p PairingURI) validate() error {
	if p.Version != PairingURIVersion {
		return fmt.Errorf("unsupported pairing URI version %d (expected %d)", p.Version, PairingURIVersion)
	}
	if err := validatePairingHost(p.Host); err != nil {
		return err
	}
	if err := validatePairingEndpoint(p.URL); err != nil {
		return err
	}
	if p.Token != "" {
		if err := checkPairingClean(p.Token); err != nil {
			return fmt.Errorf("token: %w", err)
		}
		if len(p.Token) > maxPairingTokenLen {
			return fmt.Errorf("token exceeds %d bytes", maxPairingTokenLen)
		}
		if strings.ContainsAny(p.Token, " \t") {
			return errors.New("token must not contain whitespace")
		}
	}
	if len(p.Probes) > maxPairingProbes {
		return fmt.Errorf("too many probes: %d (max %d)", len(p.Probes), maxPairingProbes)
	}
	seen := make(map[string]bool, len(p.Probes))
	for _, name := range p.Probes {
		if err := validatePairingProbeName(name); err != nil {
			return err
		}
		if seen[strings.ToLower(name)] {
			return fmt.Errorf("duplicate probe %q", name)
		}
		seen[strings.ToLower(name)] = true
	}
	return nil
}

func validatePairingHost(host string) error {
	if host == "" {
		return errors.New("pairing URI host is required")
	}
	if len(host) > maxPairingHostLen {
		return fmt.Errorf("host exceeds %d bytes", maxPairingHostLen)
	}
	if err := checkPairingClean(host); err != nil {
		return fmt.Errorf("host: %w", err)
	}
	if strings.ContainsAny(host, " \t/\\?#&=+%") {
		return fmt.Errorf("host %q contains characters not allowed in a pairing URI", host)
	}
	return nil
}

func validatePairingProbeName(name string) error {
	if name == "" {
		return errors.New("probe name is required")
	}
	if len(name) > maxPairingProbeLen {
		return fmt.Errorf("probe name %q exceeds %d bytes", name, maxPairingProbeLen)
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-') {
			return fmt.Errorf("probe name %q may only contain letters, digits, '.', '_' or '-'", name)
		}
	}
	return nil
}

// validatePairingEndpoint checks the endpoint a scanner will trust: an
// http(s) URL with a real host, no embedded credentials or fragment, a
// numeric port in range, and no SSRF-risky targets (the unspecified address,
// the cloud metadata address, or a bare loopback name that would resolve
// differently on the scanning device than on the host).
func validatePairingEndpoint(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return errors.New("endpoint url is required")
	}
	if err := checkPairingClean(raw); err != nil {
		return fmt.Errorf("endpoint url: %w", err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid endpoint url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("endpoint url scheme must be http or https, got %q", u.Scheme)
	}
	if u.User != nil {
		return errors.New("endpoint url must not embed credentials (userinfo)")
	}
	if u.Fragment != "" {
		return errors.New("endpoint url must not contain a fragment")
	}
	host := u.Hostname()
	if host == "" {
		return errors.New("endpoint url is missing a host")
	}
	// A trailing dot is the same host ("localhost."), and scanners resolve
	// shorthand numeric forms ("127.1", "2130706433", "0x7f000001") as
	// IPv4, so canonicalize before any loopback/metadata check.
	host = strings.TrimSuffix(host, ".")
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return fmt.Errorf("endpoint url has invalid port %q", port)
		}
	}
	if ip := parsePairingIP(host); ip != nil {
		switch {
		case ip.IsUnspecified():
			return errors.New("endpoint url host must not be the unspecified address (0.0.0.0 or ::)")
		case ip.IsLoopback():
			return errors.New("endpoint url host must not be loopback: a scanner resolves it on its own device")
		case ip.IsLinkLocalUnicast() && ip.To4() != nil:
			return errors.New("endpoint url must not point at a link-local address (169.254.0.0/16, including the cloud metadata address)")
		}
	}
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return errors.New("endpoint url host must not be localhost: a scanner resolves it on its own device")
	}
	return nil
}

// parsePairingIP parses a host as an IP, accepting the shorthand numeric
// IPv4 forms net.ParseIP rejects: 1-4 dot-separated parts in decimal, hex
// (0x) or octal (leading 0), where the last part fills the remaining octets
// ("127.1" == 127.0.0.1, "2130706433" == 127.0.0.1). Non-numeric hosts
// return nil.
func parsePairingIP(host string) net.IP {
	if ip := net.ParseIP(host); ip != nil {
		return ip
	}
	parts := strings.Split(host, ".")
	if len(parts) > 4 {
		return nil
	}
	var addr uint32
	for i, part := range parts {
		if part == "" {
			return nil
		}
		n, err := strconv.ParseUint(part, 0, 32)
		if err != nil {
			return nil
		}
		if i == len(parts)-1 {
			// The last part fills the remaining octets (inet_aton): it
			// occupies the low (5-len) bytes, so its shift is 0.
			if n >= uint64(1)<<(8*(5-len(parts))) {
				return nil
			}
			addr |= uint32(n)
		} else {
			if n > 255 {
				return nil
			}
			addr |= uint32(n) << (8 * (3 - i))
		}
	}
	return net.IPv4(byte(addr>>24), byte(addr>>16), byte(addr>>8), byte(addr))
}

// checkPairingClean rejects control characters (including CRLF, which would
// split a log line or terminal row) and invisible/bidi characters that can
// disguise a host or URL. It is stricter than core.Sanitize, which drops
// them silently: a pairing URI is machine-read, so anything odd is an error.
func checkPairingClean(s string) error {
	if !utf8.ValidString(s) {
		return errors.New("contains invalid UTF-8")
	}
	for _, r := range s {
		switch {
		case r < 0x20 || r == 0x7f:
			return fmt.Errorf("contains control character U+%04X", r)
		case unicode.Is(unicode.Cf, r), unicode.Is(unicode.Cc, r):
			return fmt.Errorf("contains invisible character U+%04X", r)
		}
	}
	return nil
}
