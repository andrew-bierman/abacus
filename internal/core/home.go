package core

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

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
	// Unused lists folders a move left behind that still hold abacus files: they are not read.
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

// ResolveHome decides the app home: ABACUS_HOME, then the global `home` setting, then the XDG
// folders an earlier install made (or that XDG_*_HOME explicitly names), else ~/.abacus.
func ResolveHome() (HomeInfo, error) {
	var cfgD, stD, dataD string
	legacy := false
	var errs [3]error
	for i, p := range []*string{&cfgD, &stD, &dataD} {
		spec := []xdgSpec{xdgConfig, xdgState, xdgData}[i]
		d, explicit, err := spec.dir()
		errs[i] = err
		*p = d
		if err == nil && (explicit || isDir(d)) {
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
		return HomeInfo{Mode: HomeLegacyXDG, Dir: dataD, ConfigDir: cfgD, StateDir: stD, DataDir: dataD}, nil
	}
	if defaultHome == "" {
		return HomeInfo{}, errors.New("no home directory")
	}
	i := under(defaultHome)
	i.Mode = HomeDefault
	return i, nil
}

// homeSetting reads only the `home` key of the settings file at path: an absolute folder, else "".
func homeSetting(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	var c struct {
		Home string `json:"home"`
	}
	if json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&c) != nil || !filepath.IsAbs(c.Home) {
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
