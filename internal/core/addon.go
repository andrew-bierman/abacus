package core

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/ulikunitz/xz"
)

// Add-on install: download the pinned release asset, verify its sha256 against the pin
// compiled into abacus, extract exactly one member safely, and install it atomically.
// No unpinned or unverified download is ever run; there is no env var that replaces a hash.

const (
	maxDownloadSize = 128 << 20 // 128 MiB: every pinned asset is well under this
	maxExtractSize  = 256 << 20 // 256 MiB decompressed member ceiling
)

// AddonStatus is one add-on's state for `abacus addon list`.
type AddonStatus struct {
	Name      string `json:"name"`
	Version   string `json:"version,omitempty"`
	Installed bool   `json:"installed"`
	Source    string `json:"source,omitempty"` // "addon", "override", "PATH", "sidecar" or ""
	Path      string `json:"path,omitempty"`
	Note      string `json:"note,omitempty"`
}

// AddonList reports every known add-on: pinned ones first, then any other KnownTool.
func AddonList() []AddonStatus {
	seen := map[string]bool{}
	var out []AddonStatus
	for _, p := range AddonPins {
		seen[p.Name] = true
		out = append(out, addonStatus(p.Name))
	}
	for _, n := range KnownTools {
		if !seen[n] {
			out = append(out, addonStatus(n))
		}
	}
	return out
}

func addonStatus(name string) AddonStatus {
	s := AddonStatus{Name: name}
	if p, ok := LookupAddonPin(name); ok {
		s.Version = p.Version
	}
	// Resolution order, as in LocateFound: override, installed add-on,
	// sidecar next to the executable, then PATH.
	if v := os.Getenv(toolEnvVar(name)); v != "" {
		if _, err := os.Stat(v); err == nil {
			s.Installed, s.Source, s.Path = true, "override", v
			return s
		}
		s.Note = "override points at " + v + ", which is not there"
		return s
	}
	if cfg, err := loadDefaultConfig(); err == nil {
		if v := cfg.ToolPath(name); v != "" {
			if _, err := os.Stat(v); err == nil {
				s.Installed, s.Source, s.Path = true, "override", v
				return s
			}
			s.Note = "config " + ToolPathKey(name) + " points at " + v + ", which is not there"
			return s
		}
	}
	if p := InstalledAddon(name); p != "" {
		s.Installed, s.Source, s.Path = true, "addon", p
		return s
	}
	if p, _ := sidecar(name); p != "" {
		s.Installed, s.Source, s.Path = true, "sidecar", p
		return s
	}
	if p, err := exec.LookPath(name); err == nil {
		s.Installed, s.Source, s.Path = true, "PATH", p
		return s
	}
	if p, err := reuseLegacyCopy(context.Background(), name); err == nil && p != "" {
		s.Installed, s.Source, s.Path = true, "addon", p
		return s
	}
	if pin, ok := LookupAddonPin(name); ok && pin.Kind == "npm" {
		s.Note = "no upstream release binary: put board on PATH, or run `npm install -g @vercel/board@" + pin.Version + "`"
	}
	return s
}

// toolEnvVar is the ABACUS_*_BIN override for a tool name.
func toolEnvVar(name string) string {
	switch name {
	case "bd":
		return "ABACUS_BD_BIN"
	case "beads-lease":
		return "ABACUS_BEADSLEASE_BIN"
	case "lambe":
		return "ABACUS_LAMBE_BIN"
	case "board":
		return "ABACUS_BOARD_BIN"
	case "abtop":
		return "ABACUS_ABTOP_BIN"
	case "rex":
		return "ABACUS_REX_BIN"
	}
	return ""
}

// loadDefaultConfig loads the global settings file, best-effort: a missing or
// unreadable file means no config override, not an error.
func loadDefaultConfig() (Config, error) {
	p, err := DefaultConfigPath()
	if err != nil {
		return Config{}, err
	}
	return ConfigStore{Path: p}.Load()
}

// InstallAddon downloads the pinned release for name and installs it. It is idempotent:
// an already-installed copy is verified and left alone. A legacy copy under
// <ToolsDir>/<hash>/<name> whose file passes the same checks is reused instead of downloaded.
func InstallAddon(ctx context.Context, name string) (string, error) {
	pin, ok := LookupAddonPin(name)
	if !ok {
		return "", fmt.Errorf("unknown add-on %q (try `abacus addon list`)", name)
	}
	if pin.Kind == "npm" {
		return "", fmt.Errorf("board has no upstream release binary: put it on PATH, or run `npm install -g %s@%s` (pinned %s)", pin.Package, pin.Version, pin.Version)
	}
	if pin.Kind == "script" {
		if p := InstalledAddon(name); p != "" {
			return p, nil
		}
		tmp, err := downloadScript(ctx, pin)
		if err != nil {
			return "", err
		}
		defer os.Remove(tmp)
		return installFromFile(ctx, name, tmp)
	}
	if p := InstalledAddon(name); p != "" {
		return p, nil
	}
	if p, err := reuseLegacyCopy(ctx, name); err != nil {
		return "", err
	} else if p != "" {
		return p, nil
	}
	asset, ok := pin.Assets[platformKey()]
	if !ok {
		return "", fmt.Errorf("no pinned %s release for %s", name, platformKey())
	}
	if !UnixSafeguardsAvailable {
		return "", errAddonCoordinationUnsupported
	}
	tmp, err := downloadAsset(ctx, pin, asset)
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp)
	extracted, err := extractMember(tmp, asset)
	if err != nil {
		return "", err
	}
	defer os.Remove(extracted)
	return installFromFile(ctx, name, extracted)
}

// RemoveAddon removes an installed add-on. It reports whether one was there.
func RemoveAddon(name string) (bool, error) {
	if _, ok := LookupAddonPin(name); !ok && !isKnownTool(name) {
		return false, fmt.Errorf("unknown add-on %q (try `abacus addon list`)", name)
	}
	return removeAddonFile(name)
}

func isKnownTool(name string) bool {
	for _, t := range KnownTools {
		if t == name {
			return true
		}
	}
	return false
}

func platformKey() string { return runtime.GOOS + "-" + runtime.GOARCH }

// downloadScript fetches the pinned raw script file and verifies its sha256.
func downloadScript(ctx context.Context, pin AddonPin) (string, error) {
	url := fmt.Sprintf("https://raw.githubusercontent.com/%s/v%s/%s", pin.Repo, pin.Version, pin.ScriptPath)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "abacus-addon-install")
	client := &http.Client{Timeout: 120 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("downloading %s: %w", pin.ScriptPath, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("downloading %s: %s", pin.ScriptPath, resp.Status)
	}
	root, err := ToolsDir()
	if err != nil {
		return "", err
	}
	if err := ensureRoot(root); err != nil {
		return "", err
	}
	if err := ensureAddonsDir(root); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(filepath.Join(root, "addons"), ".download-")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	h := sha256.New()
	n, err := io.Copy(f, io.TeeReader(io.LimitReader(resp.Body, maxDownloadSize+1), h))
	if err != nil {
		f.Close()
		os.Remove(tmp)
		return "", err
	}
	f.Close()
	if n > maxDownloadSize {
		os.Remove(tmp)
		return "", fmt.Errorf("downloading %s: too large", pin.ScriptPath)
	}
	if hex.EncodeToString(h.Sum(nil)) != pin.ScriptSHA256 {
		os.Remove(tmp)
		return "", fmt.Errorf("downloading %s: sha256 mismatch", pin.ScriptPath)
	}
	return tmp, nil
}

func downloadAsset(ctx context.Context, pin AddonPin, asset AddonAsset) (string, error) {
	url := fmt.Sprintf("https://github.com/%s/releases/download/v%s/%s", pin.Repo, pin.Version, asset.Asset)
	token := ""
	if pin.Private {
		var err error
		token, err = githubToken(ctx)
		if err != nil {
			return "", err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "abacus-addon-install")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{
		Timeout: 120 * time.Second,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects downloading " + asset.Asset)
			}
			if r.URL.Scheme != "https" {
				return errors.New("refusing non-https redirect downloading " + asset.Asset)
			}
			// Defense in depth: never send the token to a different host than
			// the first request's, even if the stdlib would keep it.
			if len(via) > 0 && r.URL.Host != via[0].URL.Host {
				r.Header.Del("Authorization")
			}
			return nil
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("downloading %s: %w", asset.Asset, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		if pin.Private {
			return "", fmt.Errorf("%s is a private repo: run `gh auth login` (or set GH_TOKEN) and try again", pin.Name)
		}
		return "", fmt.Errorf("downloading %s: %s", asset.Asset, resp.Status)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("downloading %s: %s", asset.Asset, resp.Status)
	}
	root, err := ToolsDir()
	if err != nil {
		return "", err
	}
	if err := ensureRoot(root); err != nil {
		return "", err
	}
	if err := ensureAddonsDir(root); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(filepath.Join(root, "addons"), ".download-")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	h := sha256.New()
	n, err := io.Copy(f, io.TeeReader(io.LimitReader(resp.Body, maxDownloadSize+1), h))
	if err != nil {
		f.Close()
		os.Remove(tmp)
		return "", fmt.Errorf("downloading %s: %w", asset.Asset, err)
	}
	f.Close()
	if n > maxDownloadSize {
		os.Remove(tmp)
		return "", fmt.Errorf("%s is larger than %d MiB; refusing it", asset.Asset, maxDownloadSize>>20)
	}
	if hex.EncodeToString(h.Sum(nil)) != asset.SHA256 {
		os.Remove(tmp)
		return "", fmt.Errorf("%s does not match its pinned sha256; refusing it", asset.Asset)
	}
	return tmp, nil
}

// githubToken returns GH_TOKEN/GITHUB_TOKEN, else `gh auth token`. A missing gh or a
// logged-out gh is a clear message, not a silent anonymous download of a private repo.
func githubToken(ctx context.Context) (string, error) {
	if v := os.Getenv("GH_TOKEN"); v != "" {
		return v, nil
	}
	if v := os.Getenv("GITHUB_TOKEN"); v != "" {
		return v, nil
	}
	if _, err := exec.LookPath("gh"); err != nil {
		return "", errors.New("beads-lease is a private repo: run `gh auth login` (or set GH_TOKEN) and try again")
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "gh", "auth", "token").Output()
	if err != nil {
		return "", errors.New("beads-lease is a private repo: run `gh auth login` (or set GH_TOKEN) and try again")
	}
	tok := strings.TrimSpace(string(out))
	if tok == "" {
		return "", errors.New("beads-lease is a private repo: `gh auth token` returned nothing; run `gh auth login`")
	}
	return tok, nil
}

// extractMember extracts exactly asset.Member from a verified .tar.gz or .tar.xz archive
// into a temp file in the add-on dir. Members are never followed outside the temp file:
// only the one named member, a regular file, within the size ceiling, is read.
func extractMember(archivePath string, asset AddonAsset) (string, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var r io.Reader = f
	switch {
	case strings.HasSuffix(asset.Asset, ".tar.gz"), strings.HasSuffix(asset.Asset, ".tgz"):
		gz, err := gzip.NewReader(f)
		if err != nil {
			return "", fmt.Errorf("reading %s: %w", asset.Asset, err)
		}
		defer gz.Close()
		r = gz
	case strings.HasSuffix(asset.Asset, ".tar.xz"):
		xr, err := xz.NewReader(f)
		if err != nil {
			return "", fmt.Errorf("reading %s: %w", asset.Asset, err)
		}
		r = xr
	default:
		return "", fmt.Errorf("unsupported archive %s", asset.Asset)
	}
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("reading %s: %w", asset.Asset, err)
		}
		if strings.TrimPrefix(hdr.Name, "./") != asset.Member {
			continue
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			return "", fmt.Errorf("%s in %s is not a regular file", asset.Member, asset.Asset)
		}
		if hdr.Size < 0 || hdr.Size > maxExtractSize {
			return "", fmt.Errorf("%s in %s is too large", asset.Member, asset.Asset)
		}
		root, err := ToolsDir()
		if err != nil {
			return "", err
		}
		if err := ensureRoot(root); err != nil {
			return "", err
		}
		if err := ensureAddonsDir(root); err != nil {
			return "", err
		}
		out, err := os.CreateTemp(filepath.Join(root, "addons"), ".extract-")
		if err != nil {
			return "", err
		}
		tmp := out.Name()
		n, err := io.Copy(out, io.LimitReader(tr, maxExtractSize+1))
		if err != nil {
			out.Close()
			os.Remove(tmp)
			return "", fmt.Errorf("extracting %s: %w", asset.Member, err)
		}
		if n > maxExtractSize {
			out.Close()
			os.Remove(tmp)
			return "", fmt.Errorf("%s in %s is too large", asset.Member, asset.Asset)
		}
		out.Close()
		return tmp, nil
	}
	return "", fmt.Errorf("%s not found in %s", asset.Member, asset.Asset)
}
