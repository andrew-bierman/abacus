package core

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/brand"
)

// InstallOptions are the seams of InstallCheck; the zero value reads the real PATH and process.
type InstallOptions struct {
	Path    string                                        // the PATH to search; "" is the empty PATH
	Self    string                                        // the running executable; "" asks the OS
	Version func(ctx context.Context, path string) string // the version a copy reports; "" when unknown
}

// InstallCheck is a module that warns when more than one abacus is on PATH, since copies from
// different installers (the curl script, Homebrew) quietly drift apart in version.
type InstallCheck struct{ o InstallOptions }

// NewInstallCheck returns the duplicate-installs module.
func NewInstallCheck(o InstallOptions) *InstallCheck {
	if o.Self == "" {
		o.Self, _ = os.Executable()
	}
	if o.Version == nil {
		o.Version = runVersion
	}
	return &InstallCheck{o}
}

// ID implements Module.
func (*InstallCheck) ID() string { return "installs" }

// Name implements Module.
func (*InstallCheck) Name() string { return brand.Name + " installs" }

// Quiet keeps the module out of the tool list.
func (*InstallCheck) Quiet() bool { return true }

// Status implements Module.
func (*InstallCheck) Status(context.Context) Status { return Status{} }

// Detect is Absent (so Doctor stays silent) unless there is more than one install.
func (m *InstallCheck) Detect(context.Context) Detection {
	if len(FindInstalls(m.o.Path)) < 2 {
		return Detection{State: Absent, Detail: "one install on PATH"}
	}
	return Detection{State: Ready}
}

// FindInstalls lists every distinct abacus executable on path, in PATH order. Copies that
// resolve to the same file (symlinks, repeated directories) count once, as the first path seen.
func FindInstalls(path string) []string {
	name := brand.Name
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	var out []string
	seen := map[string]bool{}
	for _, dir := range filepath.SplitList(path) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		p := filepath.Join(dir, name)
		fi, err := os.Stat(p)
		if err != nil || !fi.Mode().IsRegular() || (runtime.GOOS != "windows" && fi.Mode().Perm()&0o111 == 0) {
			continue
		}
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			real = p
		}
		if !seen[real] {
			seen[real] = true
			out = append(out, p)
		}
	}
	return out
}

// Doctor warns about duplicate installs: which copy runs now, which one wins on PATH, and each version.
func (m *InstallCheck) Doctor(ctx context.Context) []Check {
	found := FindInstalls(m.o.Path)
	if len(found) < 2 {
		return nil
	}
	vers := make([]string, len(found))
	var wg sync.WaitGroup
	for i, p := range found {
		wg.Add(1)
		go func() {
			defer wg.Done()
			vers[i] = m.o.Version(ctx, p)
		}()
	}
	wg.Wait()
	self, _ := filepath.EvalSymlinks(m.o.Self)
	running := -1
	var lines []string
	for i, p := range found {
		if real, _ := filepath.EvalSymlinks(p); self != "" && real == self {
			running = i
		}
		v := vers[i]
		if v == "" {
			v = "version unknown"
		}
		lines = append(lines, fmt.Sprintf("%s (%s)", p, v))
	}
	detail := fmt.Sprintf("%d copies of %s are on PATH: %s. The first one wins", len(found), brand.Name, strings.Join(lines, ", "))
	if running >= 0 {
		detail += fmt.Sprintf("; this run is %s", found[running])
	} else if m.o.Self != "" {
		detail += fmt.Sprintf("; this run is %s", m.o.Self)
	}
	return []Check{{Name: "installs", Status: StatusWarn, Detail: Sanitize(detail), Fix: Sanitize(installFix(found))}}
}

// installFix is the one-line remedy: keep the Homebrew copy when there is one, else the winner.
func installFix(found []string) string {
	keep := found[0]
	for _, p := range found {
		if isHomebrew(p) {
			keep = p
			break
		}
	}
	var drop []string
	for _, p := range found {
		if p != keep {
			drop = append(drop, p)
		}
	}
	fix := fmt.Sprintf("keep %s and delete %s", keep, strings.Join(drop, ", "))
	if isHomebrew(keep) {
		return fix + " (update with brew upgrade abacus)"
	}
	return fix + ", or keep a Homebrew copy and delete the others"
}

func isHomebrew(p string) bool {
	if real, err := filepath.EvalSymlinks(p); err == nil && strings.Contains(real, "/Cellar/") {
		return true
	}
	return strings.HasPrefix(p, "/opt/homebrew/") || strings.HasPrefix(p, "/home/linuxbrew/")
}

// runVersion asks a copy for its version (the first line of `<path> version` is "abacus X.Y.Z").
// It never fails the check: any error reads as unknown.
func runVersion(ctx context.Context, path string) string {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "version").Output()
	if err != nil {
		return ""
	}
	f := strings.Fields(strings.SplitN(string(out), "\n", 2)[0])
	if len(f) == 2 && f[0] == brand.Name {
		return f[1]
	}
	return ""
}

// AppEngineModule is the Diagnostics row that compares the version the Mac app says it is (its handshake) with
// this engine's: an app that kept running across an update talks to a newer engine, and some answers then fail to
// read. ok is false (no row) for a development build or a version the app did not give.
func AppEngineModule(app, engine string) (ModuleReport, bool) {
	if app == "" || engine == "" || app == "dev" || engine == "dev" || app == "0" {
		return ModuleReport{}, false
	}
	c := Check{Name: "app and engine", Status: StatusOK, Detail: Sanitize(fmt.Sprintf("%s %s and its engine are the same version", brand.Name, app))}
	if app != engine {
		c = Check{Name: "app and engine", Status: StatusWarn,
			Detail: Sanitize(fmt.Sprintf("%s %s is open with engine %s, so some answers may not be readable", brand.Name, app, engine)),
			Fix:    "quit Abacus and open it again; if this stays, update Abacus (Settings > General > Check Now, or brew upgrade --cask abacus-app)"}
	}
	return ModuleReport{ID: "installs", Name: brand.Name + " installs", Detection: Detection{State: Ready}, Checks: []Check{c}}, true
}
