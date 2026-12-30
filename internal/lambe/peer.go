package lambe

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Peer is one explicitly configured remote Lambe state API endpoint. Peers are opt-in: a
// descriptor discovered under the state dir is still loopback-only, while an endpoint named in
// the 0600 peer config may be a Tailscale address (MagicDNS *.ts.net name, 100.64.0.0/10 IPv4
// or fd7a:115c:a1e0::/48 IPv6). BearerToken is secret and is never logged or included in errors.
type Peer struct {
	Name        string `json:"name"`
	Addr        string `json:"addr"`
	BearerToken string `json:"bearer_token"`
}

// String keeps the bearer token out of accidental formatting of a Peer.
func (p Peer) String() string {
	name := p.Name
	if name == "" {
		name = p.Addr
	}
	return "peer " + name
}

const (
	peerSchemaVersion = 1
	maxPeers          = 64
	maxPeerFile       = 64 << 10
)

// DefaultPeersPath is where abacus looks for the opt-in Lambe peer config:
// $ABACUS_LAMBE_PEERS, else lambe-peers.json beside abacus's config.json.
func DefaultPeersPath() string {
	if p := strings.TrimSpace(os.Getenv("ABACUS_LAMBE_PEERS")); p != "" {
		return p
	}
	if cfg, err := core.DefaultConfigPath(); err == nil && cfg != "" {
		return filepath.Join(filepath.Dir(cfg), "lambe-peers.json")
	}
	return ""
}

type peerFile struct {
	SchemaVersion int       `json:"schema_version"`
	Peers         []rawPeer `json:"peers"`
}

type rawPeer struct {
	Name        string `json:"name"`
	Addr        string `json:"addr"`
	Endpoint    string `json:"endpoint"`
	BearerToken string `json:"bearer_token"`
	Token       string `json:"token"`
}

// LoadPeers reads and validates the opt-in peer config. A missing file means no peers. The file
// must be a small regular file with mode 0600: it carries bearer tokens.
func LoadPeers(path string) ([]Peer, error) {
	if path == "" {
		return nil, nil
	}
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("peer config could not be read: %s", core.Sanitize(err.Error()))
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("peer config is not a regular file")
	}
	if fi.Mode().Perm() != 0o600 {
		return nil, fmt.Errorf("peer config has mode %04o; refusing (want 0600)", fi.Mode().Perm())
	}
	if fi.Size() > maxPeerFile {
		return nil, errors.New("peer config is too large")
	}
	b, err := os.ReadFile(path) // #nosec G304 -- operator-configured peer file, checked above
	if err != nil {
		return nil, fmt.Errorf("peer config could not be read: %s", core.Sanitize(err.Error()))
	}
	if len(b) > maxPeerFile {
		return nil, errors.New("peer config is too large")
	}
	var f peerFile
	if err := json.Unmarshal(b, &f); err != nil {
		// Do not echo the decoder error's contents: the document carries secrets.
		return nil, errors.New("peer config is not valid JSON")
	}
	if f.SchemaVersion != peerSchemaVersion {
		return nil, fmt.Errorf("peer config schema_version %d unsupported (supported: %d)", f.SchemaVersion, peerSchemaVersion)
	}
	if len(f.Peers) > maxPeers {
		return nil, fmt.Errorf("peer config has %d peers; at most %d are read", len(f.Peers), maxPeers)
	}
	peers := make([]Peer, 0, len(f.Peers))
	seen := map[string]bool{}
	for i, rp := range f.Peers {
		addr := strings.TrimSpace(rp.Addr)
		if addr == "" {
			addr = strings.TrimSpace(rp.Endpoint)
		}
		token := rp.BearerToken
		if token == "" {
			token = rp.Token
		}
		name := strings.TrimSpace(rp.Name)
		if name == "" {
			name = peerHost(addr)
		}
		if name == "" || len(name) > 64 || hasControlOrSpace(name) {
			return nil, fmt.Errorf("peer %d: invalid name", i+1)
		}
		if seen[name] {
			return nil, fmt.Errorf("peer %q is listed twice", core.Sanitize(name))
		}
		seen[name] = true
		if !peerEndpointAllowed(addr) {
			return nil, fmt.Errorf("peer %q: endpoint %q is not a Tailscale address or loopback", core.Sanitize(name), core.Sanitize(addr))
		}
		if !validBearerToken(token) {
			return nil, fmt.Errorf("peer %q: missing or invalid bearer_token", core.Sanitize(name))
		}
		peers = append(peers, Peer{Name: name, Addr: addr, BearerToken: token})
	}
	return peers, nil
}

func peerHost(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	return host
}

func hasControlOrSpace(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func validBearerToken(s string) bool {
	if s == "" || len(s) > 4096 || hasControlOrSpace(s) {
		return false
	}
	return true
}

// peerEndpointAllowed reports whether an explicitly configured peer may be contacted. Loopback
// was already allowed for discovered descriptors; every other endpoint must be Tailscale.
func peerEndpointAllowed(addr string) bool {
	if loopback(addr) {
		return true
	}
	return tailscaleEndpoint(addr)
}

// tailscaleEndpoint accepts a Tailscale address as host:port: a MagicDNS *.ts.net name, a
// Tailscale IPv4 address in 100.64.0.0/10 (CGNAT), or a Tailscale IPv6 address in
// fd7a:115c:a1e0::/48. A bare hostname, userinfo or URL path is refused.
func tailscaleEndpoint(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" {
		return false
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return false
	}
	return tailscaleHost(host)
}

// tailscaleV6Prefix is the 48-bit Tailscale ULA prefix fd7a:115c:a1e0::/48.
var tailscaleV6Prefix = []byte{0xfd, 0x7a, 0x11, 0x5c, 0xa1, 0xe0}

func tailscaleHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if ip := net.ParseIP(host); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			return v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127
		}
		v6 := ip.To16()
		return v6 != nil && bytes.Equal(v6[:6], tailscaleV6Prefix)
	}
	if !strings.HasSuffix(host, ".ts.net") || len(host) > 253 || hasControlOrSpace(host) {
		return false
	}
	labelCount := 0
	for rest := host; ; {
		var label string
		var more bool
		if dot := strings.IndexByte(rest, '.'); dot >= 0 {
			label, rest, more = rest[:dot], rest[dot+1:], true
		} else {
			label = rest
		}
		labelCount++
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !(c >= 'a' && c <= 'z') && !(c >= '0' && c <= '9') && c != '-' {
				return false
			}
		}
		if !more {
			break
		}
	}
	return labelCount >= 3 // must have a name before ts.net
}
