package cli

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestPairingURI_EncodeParseRoundTrip(t *testing.T) {
	t.Parallel()
	in := PairingURI{
		Version: PairingURIVersion,
		Host:    "macmini",
		URL:     "https://macmini.tailnet.ts.net:8443",
		Token:   "tok_abc123",
		Probes:  []string{"claude-quota", "spend"},
	}
	encoded, err := in.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	// Canonical key order and escaping: url is percent-encoded, probes comma-joined.
	want := "abacus://pair?v=1&host=macmini&url=https%3A%2F%2Fmacmini.tailnet.ts.net%3A8443&token=tok_abc123&probes=claude-quota%2Cspend"
	if encoded != want {
		t.Fatalf("encoded = %q, want %q", encoded, want)
	}
	got, err := ParsePairingURI(encoded)
	if err != nil {
		t.Fatalf("ParsePairingURI: %v", err)
	}
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", got, in)
	}
	// Re-encoding the parsed value is stable (canonical form).
	again, err := got.Encode()
	if err != nil || again != encoded {
		t.Fatalf("re-encode = %q, %v; want %q", again, err, encoded)
	}
}

func TestPairingURI_MinimalRoundTrip(t *testing.T) {
	t.Parallel()
	in := PairingURI{Version: PairingURIVersion, Host: "hub", URL: "http://192.168.1.10:8443"}
	encoded, err := in.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if strings.Contains(encoded, "token=") || strings.Contains(encoded, "probes=") {
		t.Fatalf("optional fields must be omitted, got %q", encoded)
	}
	got, err := ParsePairingURI(encoded)
	if err != nil {
		t.Fatalf("ParsePairingURI: %v", err)
	}
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("round trip mismatch: got %+v, want %+v", got, in)
	}
}

func TestPairingURI_RedactedStringNeverLeaksToken(t *testing.T) {
	t.Parallel()
	p := PairingURI{Version: PairingURIVersion, Host: "macmini", URL: "https://h.example:8443", Token: "super-secret-token", Probes: []string{"quota"}}
	for _, rendered := range []string{p.RedactedString(), p.String(), fmt.Sprintf("%v", p)} {
		if strings.Contains(rendered, "super-secret-token") {
			t.Fatalf("token leaked in %q", rendered)
		}
		if !strings.Contains(rendered, "token=%2A%2A%2A") {
			t.Fatalf("expected redacted token marker in %q", rendered)
		}
		if !strings.Contains(rendered, "host=macmini") || !strings.Contains(rendered, "probes=quota") {
			t.Fatalf("redacted form lost non-secret fields: %q", rendered)
		}
	}
}

func TestPairingURI_ParseRejects(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, raw, wantSub string
	}{
		{"wrong scheme", "https://pair?v=1&host=h&url=https%3A%2F%2Fh.example%3A8443", "scheme"},
		{"wrong host", "abacus://join?v=1&host=h&url=https%3A%2F%2Fh.example%3A8443", "host must be"},
		{"path", "abacus://pair/x?v=1&host=h&url=https%3A%2F%2Fh.example%3A8443", "no path"},
		{"fragment", "abacus://pair?v=1&host=h&url=https%3A%2F%2Fh.example%3A8443#frag", "no path"},
		{"missing v", "abacus://pair?host=h&url=https%3A%2F%2Fh.example%3A8443", "missing required parameter v"},
		{"version 2", "abacus://pair?v=2&host=h&url=https%3A%2F%2Fh.example%3A8443", "version"},
		{"duplicate key", "abacus://pair?v=1&v=1&host=h&url=https%3A%2F%2Fh.example%3A8443", "more than once"},
		{"unknown key", "abacus://pair?v=1&host=h&url=https%3A%2F%2Fh.example%3A8443&extra=1", "unknown parameter"},
		{"missing host", "abacus://pair?v=1&url=https%3A%2F%2Fh.example%3A8443", "host is required"},
		{"missing url", "abacus://pair?v=1&host=h", "endpoint url is required"},
		{"crlf injection", "abacus://pair?v=1&host=h\r\n&url=https%3A%2F%2Fh.example%3A8443", "control character"},
		{"bidi override", "abacus://pair?v=1&host=h\u202e&url=https%3A%2F%2Fh.example%3A8443", "invisible character"},
		{"endpoint userinfo", "abacus://pair?v=1&host=h&url=https%3A%2F%2Fuser%3Apass%40h.example%3A8443", "userinfo"},
		{"endpoint fragment", "abacus://pair?v=1&host=h&url=https%3A%2F%2Fh.example%3A8443%23frag", "fragment"},
		{"endpoint ftp", "abacus://pair?v=1&host=h&url=ftp%3A%2F%2Fh.example%3A8443", "http or https"},
		{"endpoint bad port", "abacus://pair?v=1&host=h&url=https%3A%2F%2Fh.example%3A99999", "invalid port"},
		{"endpoint unspecified", "abacus://pair?v=1&host=h&url=http%3A%2F%2F0.0.0.0%3A8443", "unspecified"},
		{"endpoint metadata", "abacus://pair?v=1&host=h&url=http%3A%2F%2F169.254.169.254%3A8443", "metadata"},
		{"endpoint loopback", "abacus://pair?v=1&host=h&url=http%3A%2F%2F127.0.0.1%3A8443", "loopback"},
		{"endpoint loopback shorthand", "abacus://pair?v=1&host=h&url=http%3A%2F%2F127.1%3A8443", "loopback"},
		{"endpoint loopback decimal", "abacus://pair?v=1&host=h&url=http%3A%2F%2F2130706433%3A8443", "loopback"},
		{"endpoint loopback hex", "abacus://pair?v=1&host=h&url=http%3A%2F%2F0x7f000001%3A8443", "loopback"},
		{"endpoint localhost trailing dot", "abacus://pair?v=1&host=h&url=http%3A%2F%2Flocalhost.%3A8443", "localhost"},
		{"endpoint link-local", "abacus://pair?v=1&host=h&url=http%3A%2F%2F169.254.1.2%3A8443", "link-local"},
		{"empty probes", "abacus://pair?v=1&host=h&url=https%3A%2F%2Fh.example%3A8443&probes=", "must not be empty"},
		{"empty token", "abacus://pair?v=1&host=h&url=https%3A%2F%2Fh.example%3A8443&token=", "must not be empty"},
		{"version leading zero", "abacus://pair?v=01&host=h&url=https%3A%2F%2Fh.example%3A8443", "version"},
		{"version plus-encoded", "abacus://pair?v=%2B1&host=h&url=https%3A%2F%2Fh.example%3A8443", "version"},
		{"endpoint localhost", "abacus://pair?v=1&host=h&url=http%3A%2F%2Flocalhost%3A8443", "localhost"},
		{"duplicate probe", "abacus://pair?v=1&host=h&url=https%3A%2F%2Fh.example%3A8443&probes=Quota%2Cquota", "duplicate probe"},
		{"bad probe name", "abacus://pair?v=1&host=h&url=https%3A%2F%2Fh.example%3A8443&probes=bad%20name", "may only contain"},
		{"empty probe segment", "abacus://pair?v=1&host=h&url=https%3A%2F%2Fh.example%3A8443&probes=a%2C%2Cb", "empty name"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := ParsePairingURI(tc.raw)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantSub)
			}
		})
	}
}

func TestParseJoinHost_PairingURI(t *testing.T) {
	t.Parallel()
	encoded, err := (PairingURI{Version: PairingURIVersion, Host: "macmini", URL: "https://macmini.tailnet.ts.net:8443", Token: "tok_abc123", Probes: []string{"quota"}}).Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	joined, err := parseJoinHost(encoded, "", "")
	if err != nil {
		t.Fatalf("parseJoinHost(pairing URI): %v", err)
	}
	if joined.Name != "macmini" || joined.URL != "https://macmini.tailnet.ts.net:8443" || joined.BearerTokenEnv != defaultHostTokenEnv {
		t.Fatalf("unexpected join from pairing URI: %+v", joined)
	}
	// --host and --token-env override the URI's display name and env choice.
	joined, err = parseJoinHost(encoded, "alias", "MY_TOKEN")
	if err != nil || joined.Name != "alias" || joined.BearerTokenEnv != "MY_TOKEN" {
		t.Fatalf("overrides: %+v, %v", joined, err)
	}
	// A malformed pairing URI is rejected, not treated as a plain URL.
	if _, err := parseJoinHost("abacus://pair?v=2&host=h&url=https%3A%2F%2Fh.example%3A8443", "", ""); err == nil {
		t.Fatal("expected version error for v=2 pairing URI")
	}
}

func TestPairingURI_SchemeAndHostAreCaseInsensitive(t *testing.T) {
	t.Parallel()
	p, err := ParsePairingURI("ABACUS://PAIR?v=1&host=h&url=https%3A%2F%2Fh.example%3A8443")
	if err != nil {
		t.Fatalf("ParsePairingURI: %v", err)
	}
	if p.Host != "h" || p.URL != "https://h.example:8443" {
		t.Fatalf("unexpected parse: %+v", p)
	}
	// Re-encoding canonicalizes the scheme and host case.
	encoded, err := p.Encode()
	if err != nil || !strings.HasPrefix(encoded, "abacus://pair?") {
		t.Fatalf("re-encode = %q, %v", encoded, err)
	}
}

func TestPairingURI_EncodeRejectsAndLengthCap(t *testing.T) {
	t.Parallel()
	base := PairingURI{Version: PairingURIVersion, Host: "h", URL: "https://h.example:8443"}
	if _, err := base.Encode(); err != nil {
		t.Fatalf("base Encode: %v", err)
	}
	bad := base
	bad.Version = 2
	if _, err := bad.Encode(); err == nil || !strings.Contains(err.Error(), "version") {
		t.Fatalf("version 2: err=%v", err)
	}
	bad = base
	bad.Host = "has space"
	if _, err := bad.Encode(); err == nil {
		t.Fatal("host with space should be rejected")
	}
	bad = base
	bad.Token = strings.Repeat("x", maxPairingTokenLen+1)
	if _, err := bad.Encode(); err == nil || !strings.Contains(err.Error(), "token") {
		t.Fatalf("overlong token: err=%v", err)
	}
	// A URI that fits the fields but not the QR capacity is rejected, not truncated.
	bad = base
	bad.Token = strings.Repeat("x", 300)
	if _, err := bad.Encode(); err == nil || !strings.Contains(err.Error(), "QR") {
		t.Fatalf("overlong URI: err=%v", err)
	}
	// Parse enforces the same cap on input.
	if _, err := ParsePairingURI(strings.Repeat("a", MaxPairingURILength+1)); err == nil || !strings.Contains(err.Error(), "QR") {
		t.Fatalf("overlong parse: err=%v", err)
	}
}
