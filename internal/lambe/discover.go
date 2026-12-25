package lambe

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var (
	// ErrNoDaemon means no usable descriptor: API disabled, daemon down, or nothing matched.
	ErrNoDaemon = errors.New("no live daemon found (state API disabled or daemon not running)")
	// ErrAmbiguous means several live daemons matched and no selector narrowed them.
	ErrAmbiguous = errors.New("several live daemons found; pass --lambe-config to choose one")
)

// Selector narrows discovery to one daemon by instance name or config path.
type Selector struct{ Instance, ConfigPath string }

// DiscoverOptions injects the process probes so tests never touch real processes.
type DiscoverOptions struct {
	StateDir string
	Selector Selector
	Identity func(pid int) (string, error)
	PidAlive func(pid int) bool
}

// Discover follows the algorithm in Lambe's state-api doc: enumerate descriptors, skip
// unreadable, unknown-schema, stale, impostor and non-loopback entries, then select.
func Discover(o DiscoverOptions) (Descriptor, error) {
	live := DiscoverAll(o)
	switch len(live) {
	case 0:
		return Descriptor{}, ErrNoDaemon
	case 1:
		return live[0], nil
	}
	return Descriptor{}, ErrAmbiguous
}

// DiscoverAll is every live, verified daemon that matches the selector: the machine-wide set.
func DiscoverAll(o DiscoverOptions) []Descriptor {
	if o.Identity == nil {
		o.Identity = ProcessIdentity
	}
	if o.PidAlive == nil {
		o.PidAlive = pidAlive
	}
	// ReadDir, not Glob: the state dir is a path, never a pattern (a `[` in it must not hide every daemon).
	liveDir := filepath.Join(o.StateDir, "live")
	entries, _ := os.ReadDir(liveDir) // sorted by name; an unreadable dir is no daemon
	wantCfg := ""
	if o.Selector.ConfigPath != "" {
		wantCfg = normPath(o.Selector.ConfigPath)
	}
	var live []Descriptor
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "stateapi-") || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, ok := readDescriptor(filepath.Join(liveDir, e.Name()))
		if !ok {
			continue
		}
		var d Descriptor
		if json.Unmarshal(b, &d) != nil || d.SchemaVersion != 1 || d.Instance == "" || d.PID <= 0 {
			continue
		}
		// Lambe's own client refuses a descriptor without a token: so does this one.
		if d.BearerToken == "" {
			continue
		}
		if o.Selector.Instance != "" && d.Instance != o.Selector.Instance {
			continue
		}
		if wantCfg != "" && (d.ConfigPath == "" || normPath(d.ConfigPath) != wantCfg) {
			continue
		}
		if !loopback(d.Addr) || !o.PidAlive(d.PID) {
			continue
		}
		if d.Identity != "" {
			// Fail closed: a descriptor that claims an identity we cannot verify is skipped.
			got, err := o.Identity(d.PID)
			if err != nil || got != d.Identity {
				continue
			}
		}
		live = append(live, d)
	}
	return live
}

// maxDescriptor bounds a descriptor read: a real one is a few hundred bytes.
const maxDescriptor = 64 << 10

// readDescriptor reads one descriptor, refusing anything that is not a small regular file (a FIFO
// would block the read forever, a huge file would be read whole).
func readDescriptor(path string) ([]byte, bool) {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxDescriptor {
		return nil, false
	}
	b, err := os.ReadFile(path) // #nosec G304 -- a descriptor under the state dir
	if err != nil || len(b) > maxDescriptor {
		return nil, false
	}
	return b, true
}

// normPath makes a config path comparable: absolute, clean, and through symlinks when it resolves.
func normPath(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		p = a
	}
	p = filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// loopback reports whether addr is host:port with the literal host 127.0.0.1.
func loopback(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host != "127.0.0.1" {
		return false
	}
	// A numeric port keeps userinfo or path tricks (127.0.0.1:80@evil) out of the base URL.
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n > 0
}
