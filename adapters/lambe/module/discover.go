package lambe

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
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
	live, _ := discover(o)
	return live
}

// discover is DiscoverAll, and what may be a daemon but says nothing usable: a state dir that cannot be
// listed, or a descriptor that cannot be read or is of another version. A daemon that is gone, an
// impostor or one that does not match the selector is not a problem.
func discover(o DiscoverOptions) (live []Descriptor, bad []string) {
	if o.Identity == nil {
		o.Identity = ProcessIdentity
	}
	if o.PidAlive == nil {
		o.PidAlive = pidAlive
	}
	// ReadDir, not Glob: the state dir is a path, never a pattern (a `[` in it must not hide every daemon).
	liveDir := filepath.Join(o.StateDir, "live")
	entries, err := os.ReadDir(liveDir) // sorted by name
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		bad = append(bad, "the supervisor's state folder cannot be listed: "+err.Error())
	}
	wantCfg := ""
	if o.Selector.ConfigPath != "" {
		wantCfg = normPath(o.Selector.ConfigPath)
	}
	for _, e := range entries {
		if typ := e.Type(); typ != 0 && !typ.IsRegular() {
			continue
		}
		if !strings.HasPrefix(e.Name(), "stateapi-") || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, ok := readDescriptor(filepath.Join(liveDir, e.Name()))
		if !ok {
			if _, err := os.Lstat(filepath.Join(liveDir, e.Name())); err == nil { // else it has just stopped
				bad = append(bad, e.Name()+" cannot be read")
			}
			continue
		}
		var d Descriptor
		if json.Unmarshal(b, &d) != nil {
			bad = append(bad, e.Name()+" is not a descriptor")
			continue
		}
		if d.SchemaVersion != 1 {
			if d.PID <= 0 || o.PidAlive(d.PID) {
				bad = append(bad, e.Name()+" is from another version of lambe")
			}
			continue
		}
		if d.Instance == "" || d.PID <= 0 {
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
	return live, bad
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
	f, err := os.Open(path) // #nosec G304 -- a descriptor under the state dir
	if err != nil {
		return nil, false
	}
	defer f.Close()
	fi2, err := f.Stat()
	if err != nil || !os.SameFile(fi, fi2) || !fi2.Mode().IsRegular() || fi2.Size() > maxDescriptor {
		return nil, false
	}
	size := int(fi2.Size())
	buf := make([]byte, size+1)
	n := 0
	for n < len(buf) {
		k, rerr := f.Read(buf[n:])
		n += k
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return nil, false
		}
		if n > maxDescriptor {
			return nil, false
		}
	}
	if n > maxDescriptor {
		return nil, false
	}
	return buf[:n], true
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
	const prefix = "127.0.0.1:"
	if !strings.HasPrefix(addr, prefix) {
		return false
	}
	port := addr[len(prefix):]
	if len(port) == 0 {
		return false
	}
	var n uint32
	for i := 0; i < len(port); i++ {
		d := port[i] - '0'
		if d > 9 {
			return false
		}
		n = n*10 + uint32(d)
		if n > 65535 {
			return false
		}
	}
	return n > 0
}
