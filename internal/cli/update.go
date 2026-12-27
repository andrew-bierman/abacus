package cli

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
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// UpdateSource says where `abacus update` looks. The zero value means GitHub; tests point the URL at a
// local server so nothing touches the network. Only github.com is used, never the REST API, whose
// anonymous quota (60 requests an hour per address) is easily spent by other tools on the same network.
type UpdateSource struct {
	DownloadURL string       // releases and their files, default https://github.com
	APIURL      string       // the attestations API, default https://api.github.com (one request per update)
	Client      *http.Client // nil means a client with a timeout
	// Verify checks one attestation bundle for a file's sha256 and a release tag. Nil means attest.Verify against
	// the Sigstore public-good trusted root, which is fetched only when a bundle has to be verified.
	Verify func(bundle []byte, sha256Hex, tag string) error
	// GH runs `gh attestation verify` on a downloaded file; nil means run gh if it is installed. It is the
	// fallback when the attestations API cannot be reached (rate limit, offline), never for a failed verification.
	GH func(ctx context.Context, file, tag string) error
}

const (
	updateRepo       = "andrew-bierman/abacus"
	updateTimeout    = 5 * time.Minute
	maxUpdateSums    = 1 << 20
	maxUpdateArchive = 1 << 30
)

var (
	// A Homebrew-managed binary is upgraded by brew; replacing it here would be undone and confuse brew.
	brewPrefixes = []string{"/opt/homebrew/", "/usr/local/Cellar/", "/home/linuxbrew/"}
	versionRE    = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)$`)
	sumLineRE    = regexp.MustCompile(`^([0-9a-fA-F]{64}) [ *](\S+)$`)
)

// runUpdate replaces this binary with a release from GitHub after checking its sha256 against the release's
// SHA256SUMS and its build provenance attestation (the release workflow of this repository built it, at that tag).
// It runs only when a person types it: nothing in abacus checks for updates on its own.
func runUpdate(args []string, d Deps) int {
	fs := newFlagSet("update")
	fs.SetOutput(d.Err)
	check := fs.Bool("check", false, "report whether a newer release exists; change nothing")
	pin := fs.String("version", "", "install this release (vX.Y.Z) instead of the latest")
	checksumOnly := fs.Bool("checksum-only", false, "install after the sha256 check alone, without verifying the build attestation")
	if err := fs.Parse(args); err != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(d.Err, "update: unexpected argument %q\n", fs.Arg(0))
		return core.ExitUsage
	}
	if *pin != "" && !versionRE.MatchString(*pin) {
		fmt.Fprintf(d.Err, "update: --version takes a release like v1.2.3, not %q\n", core.Sanitize(*pin))
		return core.ExitUsage
	}
	if *check && *pin != "" {
		fmt.Fprintln(d.Err, "update: --check looks for the latest release and --version names one: use one")
		return core.ExitUsage
	}
	pinTag := ""
	if *pin != "" {
		pinTag = "v" + strings.TrimPrefix(*pin, "v")
	}

	exe := ""
	if !*check {
		var code int
		if exe, code = updateTarget(d); code != core.ExitOK {
			return code
		}
	}

	src := d.Update
	if src.DownloadURL == "" {
		src.DownloadURL = "https://github.com"
	}
	if src.Client == nil {
		src.Client = &http.Client{Timeout: updateTimeout}
	}
	ctx, cancel := context.WithTimeout(d.base, updateTimeout)
	defer cancel()

	tag, err := src.releaseTag(ctx, pinTag)
	if err != nil {
		return failf(d, core.CodeFailed, "update: %v\n", err)
	}
	if !versionRE.MatchString(tag) {
		return failf(d, core.CodeFailed, "update: the release is named %q, which is not a version\n", core.Sanitize(tag))
	}
	current := d.Version
	same := versionRE.MatchString(current) && strings.TrimPrefix(current, "v") == strings.TrimPrefix(tag, "v")
	newer := pinTag != "" || !versionRE.MatchString(current) || versionNewer(tag, current)

	if *check {
		switch {
		case same:
			fmt.Fprintf(d.Out, "abacus %s is the latest release.\n", current)
		case !versionRE.MatchString(current):
			fmt.Fprintf(d.Out, "This is a development build (%s). The latest release is %s.\n", core.Sanitize(current), tag)
		case newer:
			fmt.Fprintf(d.Out, "An update is available: %s (you have %s). %s\n", tag, current, updateNextStep(d))
		default:
			fmt.Fprintf(d.Out, "abacus %s is newer than the latest release (%s).\n", current, tag)
		}
		return core.ExitOK
	}
	if same {
		fmt.Fprintf(d.Out, "abacus %s is already installed; nothing to do.\n", current)
		return core.ExitOK
	}
	if !newer {
		fmt.Fprintf(d.Out, "abacus %s is newer than the latest release (%s); nothing to do. --version %s installs that release anyway.\n", current, tag, tag)
		return core.ExitOK
	}

	// Create the temp file first: it proves the directory is writable before anything is downloaded.
	tmp, err := os.CreateTemp(filepath.Dir(exe), ".abacus-update-*")
	if err != nil {
		return failf(d, core.CodeRefused, "update: cannot write next to %s (%v); nothing was changed.\nInstall abacus in a directory you own (for example ~/.local/bin, with the installer), or run this command with the permissions that directory needs.\n", exe, err)
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()

	ver := strings.TrimPrefix(tag, "v")
	name := fmt.Sprintf("abacus_%s_%s_%s.tar.gz", ver, runtime.GOOS, runtime.GOARCH)
	fmt.Fprintf(d.Out, "Downloading abacus %s for %s/%s…\n", ver, runtime.GOOS, runtime.GOARCH)
	sums, err := src.get(ctx, tag, "SHA256SUMS", maxUpdateSums)
	if err != nil {
		return failf(d, core.CodeFailed, "update: %v\n", err)
	}
	defer sums.Close()
	want, err := checksumFor(sums, name)
	if err != nil {
		return failf(d, core.CodeFailed, "update: %v\n", err)
	}
	body, err := src.get(ctx, tag, name, maxUpdateArchive)
	if err != nil {
		return failf(d, core.CodeFailed, "update: %v\n", err)
	}
	defer body.Close()
	archive, err := os.CreateTemp(filepath.Dir(exe), ".abacus-update-archive-*")
	if err != nil {
		return failf(d, core.CodeRefused, "update: cannot write next to %s (%v); nothing was changed\n", exe, err)
	}
	defer os.Remove(archive.Name())
	defer archive.Close()
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(archive, h), io.LimitReader(body, maxUpdateArchive+1)); err != nil {
		return failf(d, core.CodeFailed, "update: download failed: %v\n", err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return failf(d, core.CodeFailed, "update: checksum mismatch for %s (expected %s, got %s); nothing was changed\n", name, want, got)
	}
	if *checksumOnly {
		fmt.Fprintf(d.Out, "Skipping the build attestation check (--checksum-only); the sha256 matches SHA256SUMS.\n")
	} else if code := verifyAttestation(ctx, src, d, tag, name, archive.Name(), want); code != core.ExitOK {
		return code
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return failf(d, core.CodeFailed, "update: %v\n", err)
	}
	if err := extractBinary(archive, strings.TrimSuffix(name, ".tar.gz")+"/abacus", tmp); err != nil {
		return failf(d, core.CodeFailed, "update: %v; nothing was changed\n", err)
	}
	if err := tmp.Chmod(0o755); err != nil {
		return failf(d, core.CodeFailed, "update: %v; nothing was changed\n", err)
	}
	if err := tmp.Close(); err != nil {
		return failf(d, core.CodeFailed, "update: %v; nothing was changed\n", err)
	}
	if err := os.Rename(tmp.Name(), exe); err != nil {
		return failf(d, core.CodeFailed, "update: could not replace %s (%v); nothing was changed\n", exe, err)
	}
	fmt.Fprintf(d.Out, "Updated abacus %s to %s at %s\n", current, ver, exe)
	return core.ExitOK
}

const (
	installPlain = iota
	installBrew
	installApp
)

// installKind says who owns the binary at path. The engine inside the Mac app is part of its signed bundle (replacing
// it would break the signature, and the app's updater would replace it again); a Homebrew copy belongs to brew.
func installKind(path string) int {
	if strings.Contains(path, ".app/Contents/Helpers/") {
		return installApp
	}
	for _, pre := range brewPrefixes {
		if strings.HasPrefix(path, pre) {
			return installBrew
		}
	}
	return installPlain
}

// updateNextStep is the sentence that says how this copy of abacus gets a newer release, by who owns the binary.
func updateNextStep(d Deps) string {
	exeFn := d.Exe
	if exeFn == nil {
		exeFn = os.Executable
	}
	p, _ := exeFn()
	paths := []string{p}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		paths = append(paths, real)
	}
	for _, c := range paths {
		switch installKind(c) {
		case installApp:
			return "Update from the app (Abacus > Check for Updates)."
		case installBrew:
			return "Run `brew upgrade abacus` to install it."
		}
	}
	return "Run `abacus update` to install it."
}

// updateTarget is the real path of the running binary, or the refusal for a package-managed one.
func updateTarget(d Deps) (string, int) {
	exeFn := d.Exe
	if exeFn == nil {
		exeFn = os.Executable
	}
	p, err := exeFn()
	if err != nil {
		return "", failf(d, core.CodeFailed, "update: cannot find the running binary: %v\n", err)
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		real = p
	}
	for _, c := range []string{p, real} {
		switch installKind(c) {
		case installApp:
			return "", failf(d, core.CodeRefused, "update: this copy of abacus is inside the Abacus app and updates with it (Abacus > Check for Updates). Nothing was changed.\n")
		case installBrew:
			return "", failf(d, core.CodeRefused, "update: this copy of abacus is managed by Homebrew (%s); run `brew upgrade abacus` instead. Nothing was changed.\n", c)
		}
	}
	return real, core.ExitOK
}

// releaseTag is the pinned tag, or the latest release read from where github.com/OWNER/REPO/releases/latest
// redirects to (.../releases/tag/vX.Y.Z). That page has no API quota.
func (s UpdateSource) releaseTag(ctx context.Context, pin string) (string, error) {
	if pin != "" {
		return pin, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.DownloadURL+"/"+updateRepo+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	noFollow := *s.Client
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := noFollow.Do(req)
	if err != nil {
		return "", fmt.Errorf("cannot reach the release server: %v", err)
	}
	defer resp.Body.Close()
	if err := statusError(resp); err != nil {
		return "", err
	}
	loc := resp.Header.Get("Location")
	i := strings.LastIndex(loc, "/releases/tag/")
	if resp.StatusCode < 300 || resp.StatusCode > 399 || i < 0 {
		return "", fmt.Errorf("the release server did not name a latest release (answered %s)", resp.Status)
	}
	tag, _ := url.PathUnescape(loc[i+len("/releases/tag/"):])
	return tag, nil
}

// statusError explains a rate-limit answer in words; other non-redirect failures keep the status text.
func statusError(resp *http.Response) error {
	switch {
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		msg := "GitHub rate limit reached; try again later"
		if ra := resp.Header.Get("Retry-After"); ra != "" {
			msg += " (retry after " + core.Sanitize(ra) + "s)"
		} else if resp.Header.Get("X-RateLimit-Remaining") == "0" {
			if sec, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
				msg += " (resets at " + time.Unix(sec, 0).Format("15:04") + ")"
			}
		}
		return errors.New(msg)
	case resp.StatusCode >= 400:
		return fmt.Errorf("the release server answered %s", resp.Status)
	}
	return nil
}

func (s UpdateSource) get(ctx context.Context, tag, file string, limit int64) (io.ReadCloser, error) {
	u := fmt.Sprintf("%s/%s/releases/download/%s/%s", s.DownloadURL, updateRepo, tag, file)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot download %s: %v", file, err)
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, fmt.Errorf("there is no release %s with %s", tag, file)
	}
	if err := statusError(resp); err != nil || resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		if err == nil {
			err = fmt.Errorf("the release server answered %s", resp.Status)
		}
		return nil, fmt.Errorf("cannot download %s: %v", file, err)
	}
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(resp.Body, limit), resp.Body}, nil
}

// checksumFor finds the one SHA256SUMS line for name.
func checksumFor(r io.Reader, name string) (string, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return "", fmt.Errorf("download failed: %v", err)
	}
	var found []string
	for _, l := range strings.Split(string(b), "\n") {
		if m := sumLineRE.FindStringSubmatch(strings.TrimSpace(l)); m != nil && m[2] == name {
			found = append(found, strings.ToLower(m[1]))
		}
	}
	if len(found) != 1 {
		return "", fmt.Errorf("SHA256SUMS has no single checksum for %s; this release may not include your platform", name)
	}
	return found[0], nil
}

func extractBinary(r io.Reader, member string, w io.Writer) error {
	zr, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("the archive is not readable: %v", err)
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("the archive has no %s", member)
		}
		if err != nil {
			return fmt.Errorf("the archive is not readable: %v", err)
		}
		if h.Name != member || h.Typeflag != tar.TypeReg {
			continue
		}
		n, err := io.Copy(w, io.LimitReader(tr, maxUpdateArchive))
		if err != nil {
			return fmt.Errorf("the archive is not readable: %v", err)
		}
		if n == 0 {
			return errors.New("the release contains an empty binary")
		}
		return nil
	}
}

// versionNewer reports whether a is a higher X.Y.Z than b; both match versionRE.
func versionNewer(a, b string) bool {
	pa, pb := versionRE.FindStringSubmatch(a), versionRE.FindStringSubmatch(b)
	for i := 1; i <= 3; i++ {
		x, _ := strconv.Atoi(pa[i])
		y, _ := strconv.Atoi(pb[i])
		if x != y {
			return x > y
		}
	}
	return false
}
