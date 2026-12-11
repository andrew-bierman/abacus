package core

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// A program started from Finder, the Dock, launchd or cron gets a minimal PATH (/usr/bin:/bin:/usr/sbin:/sbin) and
// no shell profile, so it cannot find anything the user installed: agent runners (opencode, claude, codex), Rex,
// Homebrew tools, bun and node shims. ApplyLoginPath fixes that once at startup, in the engine, so every tool abacus
// runs (and the bridge `abacus tool`) sees the PATH the user has in a terminal. It never logs or returns the
// environment, only the PATH it asked the shell for.

const (
	pathSentinel  = "__ABACUS_PATH__"
	probeGuardEnv = "ABACUS_LOGIN_PATH_PROBE" // set in the probe shell so a profile that runs abacus cannot recurse
	// LoginPathEnv turns the behavior off (0, off) or on even when PATH looks complete (1, on, login).
	LoginPathEnv = "ABACUS_LOGIN_PATH"
)

// loginShellTimeout bounds the probe so a slow profile never delays a launch (a variable for tests).
var loginShellTimeout = 3 * time.Second

var (
	loginPathApplied atomic.Bool
	loginMu          sync.Mutex
	loginCache       = map[string]loginResult{}
)

type loginResult struct {
	path string
	ok   bool
}

// LoginPathApplied is true when this process replaced a minimal PATH with the user's login-shell PATH.
func LoginPathApplied() bool { return loginPathApplied.Load() }

// pathLooksMinimal is a PATH with none of the places user-installed tools live.
func pathLooksMinimal(path, home string) bool {
	for _, d := range filepath.SplitList(path) {
		switch d {
		case "/opt/homebrew/bin", "/usr/local/bin", filepath.Join(home, ".local", "bin"):
			return false
		}
	}
	return true
}

// fallbackDirs are common install places, added (when they exist) after the login shell's own PATH.
func fallbackDirs(home string) []string {
	d := []string{"/opt/homebrew/bin", "/opt/homebrew/sbin", "/usr/local/bin"}
	if home != "" {
		d = append(d, filepath.Join(home, ".local", "bin"), filepath.Join(home, ".bun", "bin"), filepath.Join(home, ".cargo", "bin"), filepath.Join(home, "go", "bin"))
	}
	return d
}

// mergePath is the login PATH first, then the current one, then the fallbacks that exist; absolute entries only, no repeats.
func mergePath(login, current string, fallback []string) string {
	var out []string
	seen := map[string]bool{}
	add := func(d string, mustExist bool) {
		if d == "" || !filepath.IsAbs(d) || seen[d] {
			return
		}
		if mustExist {
			if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
				return
			}
		}
		seen[d] = true
		out = append(out, d)
	}
	for _, d := range filepath.SplitList(login) {
		add(d, false)
	}
	for _, d := range filepath.SplitList(current) {
		add(d, false)
	}
	for _, d := range fallback {
		add(d, true)
	}
	return strings.Join(out, string(os.PathListSeparator))
}

// loginShell is the user's shell: $SHELL when it is an executable file, else zsh on a Mac and sh elsewhere.
func loginShell() string {
	if s := os.Getenv("SHELL"); filepath.IsAbs(s) {
		if fi, err := os.Stat(s); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return s
		}
	}
	if runtime.GOOS == "darwin" {
		return "/bin/zsh"
	}
	return "/bin/sh"
}

// cappedBuffer keeps at most max bytes, so a profile that prints without end cannot grow memory.
type cappedBuffer struct {
	bytes.Buffer
	max int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// loginShellPATH asks shell for its PATH as a login, interactive shell. Whatever the profile prints is ignored: the
// answer sits between two markers. The probe is bounded by loginShellTimeout and the result is cached per shell.
func loginShellPATH(ctx context.Context, shell string) (string, bool) {
	loginMu.Lock()
	defer loginMu.Unlock()
	if r, ok := loginCache[shell]; ok {
		return r.path, r.ok
	}
	ctx, cancel := context.WithTimeout(ctx, loginShellTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-l", "-i", "-c", `printf '%s%s%s' `+pathSentinel+` "$PATH" `+pathSentinel)
	if err := setProcessGroup(cmd); err != nil {
		return "", false
	}
	cmd.Env = append(os.Environ(), probeGuardEnv+"=1")
	cmd.Stdin = nil // /dev/null
	out := &cappedBuffer{max: 1 << 16}
	cmd.Stdout = out
	cmd.WaitDelay = 500 * time.Millisecond
	var res loginResult
	if err := cmd.Run(); err == nil || out.Len() > 0 {
		s := out.String()
		if i := strings.Index(s, pathSentinel); i >= 0 {
			rest := s[i+len(pathSentinel):]
			if j := strings.Index(rest, pathSentinel); j >= 0 && !strings.ContainsAny(rest[:j], "\n\r\x00") {
				res = loginResult{rest[:j], rest[:j] != ""}
			}
		}
	}
	loginCache[shell] = res
	return res.path, res.ok
}

// LoginPATH is the PATH of the user's login shell, for a caller that needs it even when the current PATH looks fine.
func LoginPATH(ctx context.Context) (string, bool) {
	if runtime.GOOS == "windows" || os.Getenv(probeGuardEnv) != "" {
		return "", false
	}
	return loginShellPATH(ctx, loginShell())
}

// FindOnLoginPath is where name is on the login shell's PATH, "" when it is not there.
func FindOnLoginPath(ctx context.Context, name string) string {
	p, ok := LoginPATH(ctx)
	if !ok {
		return ""
	}
	for _, d := range filepath.SplitList(p) {
		if !filepath.IsAbs(d) {
			continue
		}
		f := filepath.Join(d, name)
		if fi, err := os.Stat(f); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return f
		}
	}
	return ""
}

// ApplyLoginPath replaces a minimal PATH with the login shell's PATH merged with the usual install places. It runs
// only when PATH looks minimal (no /opt/homebrew/bin, /usr/local/bin or ~/.local/bin) or ABACUS_LOGIN_PATH=1, never
// when ABACUS_LOGIN_PATH=0, and never blocks for longer than the probe timeout. It reports whether PATH changed.
func ApplyLoginPath(ctx context.Context) bool {
	if runtime.GOOS == "windows" {
		return false
	}
	home, _ := os.UserHomeDir()
	switch strings.ToLower(os.Getenv(LoginPathEnv)) {
	case "0", "off", "false", "no":
		return false
	case "1", "on", "login", "true", "yes":
	default:
		if !pathLooksMinimal(os.Getenv("PATH"), home) {
			return false
		}
	}
	login, _ := LoginPATH(ctx)
	merged := mergePath(login, os.Getenv("PATH"), fallbackDirs(home))
	if merged == "" || merged == os.Getenv("PATH") {
		return false
	}
	if os.Setenv("PATH", merged) != nil {
		return false
	}
	loginPathApplied.Store(true)
	return true
}
