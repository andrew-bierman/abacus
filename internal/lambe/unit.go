package lambe

import (
	"html"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// The background service is a launchd or systemd unit that may run a config of its own (a hand-written unit can run a hub
// config). Abacus checks and manages that config, not a guess, and falls back to its own when there is no unit.

// unitConfigRe captures the value of -config: the next <string> of a plist, or a systemd word after a
// space or `=` (quoted, or unquoted up to the next whitespace so a following flag is not swallowed).
var unitConfigRe = regexp.MustCompile(`-{1,2}config(?:</string>\s*<string>([^<]+)|(?:=|\s+)(?:"([^"\n]+)"|([^\s"<]+)))`)

// uncommented drops the comment lines of a unit (systemd's `#` and `;`), so a disabled ExecStart never wins.
func uncommented(body string) string {
	lines := strings.Split(body, "\n")
	kept := lines[:0]
	for _, l := range lines {
		if t := strings.TrimSpace(l); strings.HasPrefix(t, "#") || strings.HasPrefix(t, ";") {
			continue
		}
		kept = append(kept, l)
	}
	return strings.Join(kept, "\n")
}

// unitFiles are where lambe's service install writes the unit, per OS.
func unitFiles(home, goos string) []string {
	if goos == "darwin" {
		return []string{filepath.Join(home, "Library", "LaunchAgents", "com.lambe.daemon.plist")}
	}
	return []string{filepath.Join(home, ".config", "systemd", "user", "lambe.service")}
}

// unitConfig is the -config a unit runs, "" when the unit is absent, has none, or names a file that is not there.
func unitConfig(files []string) string {
	for _, f := range files {
		b, err := os.ReadFile(f) // #nosec G304 -- the fixed unit locations under the user's home
		if err != nil || len(b) > 1<<16 {
			continue
		}
		m := unitConfigRe.FindStringSubmatch(uncommented(string(b)))
		if m == nil {
			continue
		}
		c := strings.NewReplacer("%%", "%", "$$", "$").Replace(html.UnescapeString(strings.TrimSpace(m[1] + m[2] + m[3])))
		if fi, err := os.Stat(c); filepath.IsAbs(c) && err == nil && fi.Mode().IsRegular() {
			return filepath.Clean(c)
		}
	}
	return ""
}

// UnitConfig is the config the installed background service runs, "" when there is none (or on demo data).
func (m *Module) UnitConfig() string {
	if m.o.Demo {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return unitConfig(unitFiles(home, runtime.GOOS))
}

// checkedConfig is the config Doctor and the tool bridge use: the service's own when it has one, else Abacus's.
func (m *Module) checkedConfig() (path string, fromUnit bool) {
	if u := m.UnitConfig(); u != "" {
		return u, true
	}
	p, _ := m.config()
	return p, false
}
