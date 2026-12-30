package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/andrew-bierman/abacus/internal/brand"
)

// The app home is the one folder abacus keeps what it owns in: the settings file, state (audit
// log, recent trackers, search history), the built-in tools, the fleet workspace and caches. It is
// never asked for. The default is ~/.abacus on every OS: one visible, easy-to-find place that a
// native app and the terminal share (the Application Support folder is hidden from users and has
// no meaning on Linux). Installs from before the app home keep using the XDG folders they already
// have, so nothing is moved or orphaned.

// HomeEnv overrides the app home (an absolute folder path).
const HomeEnv = "ABACUS_HOME"

// HomeKey is the global-only setting that moves the app home. The settings file itself stays in
// its starting place (it is how the move is found); everything else moves.
const HomeKey = "home"

// Home modes, in the order they win.
const (
	HomeFromEnv     = "env"        // ABACUS_HOME
	HomeFromSetting = "setting"    // the global `home` setting
	HomeLegacyXDG   = "legacy-xdg" // folders an earlier version already made, kept as they are
	HomeDefault     = "default"    // ~/.abacus
)

// HomeInfo is where abacus keeps its files and why there.
type HomeInfo struct {
	Mode      string `json:"mode"`
	Dir       string `json:"dir"`        // the app home (the data folder in legacy-xdg mode)
	ConfigDir string `json:"config_dir"` // settings file, saved filters, Lambe config
	StateDir  string `json:"state_dir"`  // audit log, recent trackers, tree state, search history
	DataDir   string `json:"data_dir"`   // tools and the fleet workspace
	// Unused lists abacus folders that are not read: what a move left behind, or a ~/.abacus beside the XDG folders in use.
	Unused []string `json:"unused,omitempty"`
}

type xdgSpec struct{ env, fallback string }

var (
	xdgConfig = xdgSpec{"XDG_CONFIG_HOME", ".config"}
	xdgState  = xdgSpec{"XDG_STATE_HOME", filepath.Join(".local", "state")}
	xdgData   = xdgSpec{"XDG_DATA_HOME", filepath.Join(".local", "share")}
)

func (s xdgSpec) dir() (string, bool, error) {
	explicit := false
	if x := os.Getenv(s.env); filepath.IsAbs(x) {
		return filepath.Join(x, brand.Name), true, nil
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return "", explicit, errors.New("no home directory")
	}
	return filepath.Join(home, s.fallback, brand.Name), false, nil
}

func isDir(p string) bool { fi, err := os.Stat(p); return err == nil && fi.IsDir() }

// earlierConfigDir reports whether the XDG config folder holds files an earlier version kept there.
// config.toml (with the temp file `abacus init` writes beside it) and probes.d always live in that
// folder, whatever the app home, so they alone do not make it an earlier install: without this,
// the first `abacus init` on a ~/.abacus install would switch every later run to the XDG folders.
func earlierConfigDir(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		n := e.Name()
		if n == "config.toml" || n == "probes.d" || (strings.HasPrefix(n, ".config-") && strings.HasSuffix(n, ".toml.tmp")) {
			continue
		}
		return true
	}
	return false
}

// ResolveHome decides the app home: ABACUS_HOME, then the global `home` setting, then the XDG
// folders an earlier install made (or that XDG_*_HOME explicitly names), else ~/.abacus. The config
// folder counts as an earlier install only when it holds more than config.toml and probes.d.
func ResolveHome() (HomeInfo, error) {
	var cfgD, stD, dataD string
	legacy := false
	var errs [3]error
	for i, p := range []*string{&cfgD, &stD, &dataD} {
		spec := []xdgSpec{xdgConfig, xdgState, xdgData}[i]
		d, explicit, err := spec.dir()
		errs[i] = err
		*p = d
		made := isDir(d)
		if i == 0 {
			made = earlierConfigDir(d)
		}
		if err == nil && (explicit || made) {
			legacy = true
		}
	}
	userHome, herr := os.UserHomeDir()
	defaultHome := ""
	if herr == nil && filepath.IsAbs(userHome) {
		defaultHome = filepath.Join(userHome, "."+brand.Name)
	}
	under := func(dir string) HomeInfo {
		return HomeInfo{Dir: dir, ConfigDir: dir, StateDir: filepath.Join(dir, "state"), DataDir: dir}
	}
	if h := os.Getenv(HomeEnv); h != "" {
		if !filepath.IsAbs(h) {
			return HomeInfo{}, errors.New(HomeEnv + " must be an absolute folder path")
		}
		i := under(filepath.Clean(h))
		i.Mode = HomeFromEnv
		return i, nil
	}
	boot := defaultHome // where the settings file starts: the legacy config folder when there is one
	if legacy && errs[0] == nil {
		boot = cfgD
	}
	if boot != "" {
		if h := homeSetting(filepath.Join(boot, "config.json")); h != "" {
			i := under(h)
			i.ConfigDir, i.Mode = boot, HomeFromSetting
			if legacy {
				for _, old := range []string{stD, dataD} {
					if old != "" && old != h && isDir(old) {
						i.Unused = append(i.Unused, old)
					}
				}
			}
			return i, nil
		}
	}
	if legacy {
		if errs[0] != nil || errs[1] != nil || errs[2] != nil {
			return HomeInfo{}, errors.New("no home directory")
		}
		i := HomeInfo{Mode: HomeLegacyXDG, Dir: dataD, ConfigDir: cfgD, StateDir: stD, DataDir: dataD}
		if defaultHome != "" && isDir(defaultHome) {
			i.Unused = append(i.Unused, defaultHome) // a ~/.abacus beside the XDG folders is not read: say so
		}
		return i, nil
	}
	if defaultHome == "" {
		return HomeInfo{}, errors.New("no home directory")
	}
	i := under(defaultHome)
	i.Mode = HomeDefault
	return i, nil
}

// homeSetting is the global `home` setting at path (an absolute folder), else "".
func homeSetting(path string) string {
	c, err := ConfigStore{Path: path}.Load()
	if err != nil || !filepath.IsAbs(c.Home) {
		return ""
	}
	return filepath.Clean(c.Home)
}

// appDir is the folder for one kind of file, from the resolved app home.
func appDir(env string) (string, error) {
	h, err := ResolveHome()
	if err != nil {
		return "", err
	}
	switch env {
	case xdgConfig.env:
		return h.ConfigDir, nil
	case xdgState.env:
		return h.StateDir, nil
	}
	return h.DataDir, nil
}
