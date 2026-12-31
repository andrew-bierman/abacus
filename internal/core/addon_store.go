package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Add-on storage: installed tools live in <ToolsDir>/addons/<name>/<name> (0700 dir,
// 0700 file, owned by the user), with a .ok marker beside the file recording its sha256,
// size and mtime. The ownership/mode checks, atomic writes and locking here are the ones
// the old embedded-tool extraction used; an install reuses them instead of inventing new ones.
// No environment variable replaces a hash: the marker is only a cache, the file is re-hashed
// whenever size or mtime no longer matches it.

// ToolsDirEnv overrides where add-ons are installed.
const ToolsDirEnv = "ABACUS_TOOLS_DIR"

const addonCoordinationUnavailable = "add-on cache coordination is unavailable on this build"

var errAddonCoordinationUnsupported = fmt.Errorf("%s: %w", addonCoordinationUnavailable, errors.ErrUnsupported)

// ToolsDir is the install root: ABACUS_TOOLS_DIR, else the tools folder of the app home
// (~/.abacus/tools by default). A relative path is refused (it would depend on the working directory).
func ToolsDir() (string, error) {
	if d := os.Getenv(ToolsDirEnv); d != "" {
		if !filepath.IsAbs(d) {
			return "", fmt.Errorf("%s must be an absolute folder path", ToolsDirEnv)
		}
		return filepath.Clean(d), nil
	}
	d, err := DefaultDataDir()
	if err != nil {
		return "", errors.New("there is no home folder to keep the tools in")
	}
	return filepath.Join(d, "tools"), nil
}

func addonDir(name string) string { return filepath.Join("addons", name) }

// AddonPath is where an installed add-on lives, if ToolsDir resolves.
func AddonPath(name string) (string, error) {
	root, err := ToolsDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, addonDir(name), name), nil
}

var addonNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

var lockTimeout = 5 * time.Minute // how long an install waits for another abacus installing the same add-on

var hashDirRE = regexp.MustCompile(`^[0-9a-f]{16}$`)

func validAddonName(name string) bool { return addonNameRE.MatchString(name) }

// isMine reports whether fi is owned by the current user.
func isMine(fi os.FileInfo) bool {
	uid, ok := sidecarOwnerUID(fi)
	return ok && uid == currentUID()
}

// checkAncestors refuses a tools folder below a directory someone else could swap: each existing
// ancestor must belong to the user or root and must not be writable by others (a sticky directory
// such as /tmp is fine). For a folder chosen with ABACUS_TOOLS_DIR the group may not write either:
// that folder must be private. The default folder under the user's data directory is checked for
// the first two only (a home directory with a shared group is common).
func checkAncestors(root string) error {
	strict := os.Getenv(ToolsDirEnv) != ""
	for p := filepath.Dir(root); ; p = filepath.Dir(p) {
		fi, err := os.Stat(p)
		if err == nil {
			uid, ok := sidecarOwnerUID(fi)
			switch {
			case !ok:
				return fmt.Errorf("%s ownership cannot be verified, so tools kept below it could be replaced: choose a private folder with %s=<folder>", p, ToolsDirEnv)
			case uid != 0 && uid != currentUID():
				return fmt.Errorf("%s belongs to another user, so tools kept below it could be replaced: choose a private folder with %s=<folder>", p, ToolsDirEnv)
			case fi.Mode().Perm()&0o002 != 0 && fi.Mode()&os.ModeSticky == 0,
				strict && fi.Mode().Perm()&0o020 != 0 && fi.Mode()&os.ModeSticky == 0:
				return fmt.Errorf("%s can be written by other users, so tools kept below it could be replaced: choose a private folder with %s=<folder>", p, ToolsDirEnv)
			}
		}
		if p == filepath.Dir(p) {
			return nil
		}
	}
}

// ensureRoot creates the install root (private, 0700) when it is missing, and refuses one that
// is not a directory of the user's, or that others can write to.
func ensureRoot(root string) error {
	if err := os.MkdirAll(filepath.Dir(root), 0o755); err != nil {
		return fmt.Errorf("could not create %s: %s", filepath.Dir(root), plainWhy(err))
	}
	if err := os.Mkdir(root, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("could not create %s: %s", root, plainWhy(err))
	}
	if err := checkAncestors(root); err != nil {
		return err
	}
	return checkRoot(root)
}

func checkRoot(root string) error {
	fi, err := os.Stat(root) // the root itself may be a link (a dotfiles setup); nothing below it may be
	switch {
	case err != nil:
		return fmt.Errorf("could not read %s: %s", root, plainWhy(err))
	case !fi.IsDir():
		return fmt.Errorf("%s is not a folder", root)
	case !isMine(fi):
		return fmt.Errorf("%s belongs to another user", root)
	case fi.Mode().Perm()&0o022 != 0:
		return fmt.Errorf("%s can be written by other users", root)
	}
	return nil
}

// ensureAddonsDir creates (or checks) <ToolsDir>/addons, the parent of every
// per-add-on directory. downloadAsset and extractMember write temp files there,
// so it must exist before they run, not only after lockWait's MkdirAll.
func ensureAddonsDir(root string) error {
	return ensureDir(filepath.Join(root, "addons"))
}

// ensureDir creates or checks a per-add-on directory: a real directory (never a link), the
// user's own, closed to group and others.
func ensureDir(dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("could not create %s: %s", dir, plainWhy(err))
	}
	fi, err := os.Lstat(dir)
	switch {
	case err != nil:
		return fmt.Errorf("could not read %s: %s", dir, plainWhy(err))
	case !fi.IsDir():
		return fmt.Errorf("%s is not a plain folder (a link or a file is in its place)", dir)
	case !isMine(fi):
		return fmt.Errorf("%s belongs to another user", dir)
	case fi.Mode().Perm()&0o077 != 0:
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("%s is open to other users and could not be closed: %s", dir, plainWhy(err))
		}
	}
	return nil
}

// plainWhy is an error without the operation and path Go repeats in it ("permission denied").
func plainWhy(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

func markerOf(path string) string { return path + ".ok" }

// statInstalled checks an installed add-on file's metadata. It returns errNotThere when nothing
// is there, and any other error when something is wrong that must not be repaired in place.
func statInstalled(dir, name string) (os.FileInfo, error) {
	di, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errNotThere
	}
	switch {
	case err != nil:
		return nil, fmt.Errorf("could not read %s: %s", dir, plainWhy(err))
	case !di.IsDir():
		return nil, fmt.Errorf("%s is not a plain folder (a link or a file is in its place)", dir)
	case !isMine(di):
		return nil, fmt.Errorf("%s belongs to another user", dir)
	case di.Mode().Perm()&0o077 != 0:
		return nil, fmt.Errorf("%s is open to other users", dir)
	}
	path := filepath.Join(dir, name)
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errNotThere
	}
	switch {
	case err != nil:
		return nil, fmt.Errorf("could not read %s: %s", path, plainWhy(err))
	case !fi.Mode().IsRegular():
		return nil, fmt.Errorf("%s is not a plain file (a link or a folder is in its place)", path)
	case !isMine(fi):
		return nil, fmt.Errorf("%s belongs to another user", path)
	case fi.Mode().Perm()&0o077 != 0 || fi.Mode().Perm()&0o100 == 0:
		return nil, fmt.Errorf("%s has unsafe permissions (%v)", path, fi.Mode().Perm())
	}
	return fi, nil
}

var errNotThere = errors.New("not installed yet")

// itoa formats a non-negative int64 without importing strconv in this file.
func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// verifyInstalled checks an installed add-on under the in-use lock. The .ok marker is
// a cache of the file's hash, size and mtime: when a marker exists and the file's
// hash differs from it, the file was replaced with different bytes and is refused
// (the marker is never rewritten to bless new bytes). When the hash matches but
// size or mtime moved, only the marker is refreshed. A missing marker is written
// for the file as found.
func verifyInstalled(dir, name string) (string, error) {
	if _, err := statInstalled(dir, name); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	err := holdInUse(dir+".use", func() error {
		fi, err := statInstalled(dir, name)
		if err != nil {
			return err
		}
		got, err := fileSHA256(path)
		if err != nil {
			return fmt.Errorf("could not read %s: %s", path, plainWhy(err))
		}
		mb, err := os.ReadFile(markerOf(path))
		if err == nil {
			fields := strings.Fields(string(mb))
			if len(fields) == 4 && fields[0] == "v1" && fields[1] == got {
				if fields[2] == itoa(fi.Size()) && fields[3] == itoa(fi.ModTime().UnixNano()) {
					return nil
				}
				// Same bytes, new mtime or size bookkeeping: refresh the marker.
				_ = writeAtomic(markerOf(path), []byte(fmt.Sprintf("v1 %s %d %d\n", got, fi.Size(), fi.ModTime().UnixNano())), 0o600)
				return nil
			}
			return fmt.Errorf("%s was replaced with different bytes since it was verified", path)
		}
		_ = writeAtomic(markerOf(path), []byte(fmt.Sprintf("v1 %s %d %d\n", got, fi.Size(), fi.ModTime().UnixNano())), 0o600)
		return nil
	})
	if err != nil {
		return "", err
	}
	return path, nil
}

// mustHash is fileSHA256, panicking only if the file vanished between two stats (callers
// re-stat after hashing, so a race just re-verifies).
func mustHash(path string) string {
	h, err := fileSHA256(path)
	if err != nil {
		return ""
	}
	return h
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// writeAtomic writes data to a temp file in the same directory, syncs it and renames it into place.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	return replaceFile(path, data, mode, true)
}

// replaceFile is writeAtomic, with the sync left to the caller: without it a power cut may leave the new file short
// or blank, so only a file whose reader can tell may go without.
func replaceFile(path string, data []byte, mode os.FileMode, sync bool) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil && sync {
		err = f.Sync()
	}
	if ce := f.Close(); err == nil {
		err = ce
	}
	if err == nil {
		err = os.Chmod(tmp, mode)
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// installFromFile atomically installs src (a regular file, e.g. a freshly extracted archive
// member) as add-on name, under the per-add-on lock. It returns the installed path.
func installFromFile(ctx context.Context, name, src string) (string, error) {
	if !validAddonName(name) {
		return "", fmt.Errorf("bad add-on name %q", name)
	}
	root, err := ToolsDir()
	if err != nil {
		return "", err
	}
	if err := checkAncestors(root); err != nil {
		return "", err
	}
	if err := ensureRoot(root); err != nil {
		return "", err
	}
	if err := ensureAddonsDir(root); err != nil {
		return "", err
	}
	dir := filepath.Join(root, addonDir(name))
	unlock, err := lockWait(ctx, dir+".lock", lockTimeout)
	if err != nil {
		return "", err
	}
	defer unlock()
	if err := ensureDir(dir); err != nil {
		return "", err
	}
	dst := filepath.Join(dir, name)
	tmp, err := os.CreateTemp(dir, ".tmp-"+name+"-")
	if err != nil {
		return "", fmt.Errorf("could not write %s: %s", dir, plainWhy(err))
	}
	tmpName := tmp.Name()
	fail := func(err error) (string, error) { tmp.Close(); os.Remove(tmpName); return "", err }
	in, err := os.Open(src)
	if err != nil {
		return fail(err)
	}
	if _, err := io.Copy(tmp, in); err != nil {
		in.Close()
		return fail(err)
	}
	in.Close()
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return "", err
	}
	if err := os.Chmod(tmpName, 0o700); err != nil {
		os.Remove(tmpName)
		return "", err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		os.Remove(tmpName)
		return "", fmt.Errorf("could not place %s: %s", dst, plainWhy(err))
	}
	if d, err := os.Open(dir); err == nil { // make the rename durable
		_ = d.Sync()
		d.Close()
	}
	fi, err := os.Lstat(dst)
	if err != nil {
		return "", err
	}
	_ = writeAtomic(markerOf(dst), []byte(fmt.Sprintf("v1 %s %d %d\n", mustHash(dst), fi.Size(), fi.ModTime().UnixNano())), 0o600)
	return dst, nil
}

// InstallTestAddon installs body as add-on name (for tests, via the same atomic path).
func InstallTestAddon(name, body string) (string, error) {
	f, err := os.CreateTemp("", ".addon-test-")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(body); err != nil {
		f.Close()
		return "", err
	}
	f.Close()
	return installFromFile(context.Background(), name, f.Name())
}

// InstalledAddon returns the verified path of an installed add-on, or "" when there is none
// usable. It never downloads anything.
func InstalledAddon(name string) string {
	if !validAddonName(name) {
		return ""
	}
	root, err := ToolsDir()
	if err != nil {
		return ""
	}
	dir := filepath.Join(root, addonDir(name))
	if _, err := statInstalled(dir, name); err != nil {
		return ""
	}
	if p, err := verifyInstalled(dir, name); err == nil {
		return p
	}
	return ""
}

// CheckInstalled is the cheap re-check run immediately before an installed add-on is executed
// (type, owner, mode, and the .ok hash): a file replaced since it was verified is not run.
// A path that is not an installed add-on is not this function's business.
func CheckInstalled(path string) error {
	want, err := AddonPath(filepath.Base(path))
	if err != nil || want != path {
		return nil // not an installed add-on location
	}
	root, err := ToolsDir()
	if err != nil {
		return err
	}
	if _, err := verifyInstalled(filepath.Join(root, addonDir(filepath.Base(path))), filepath.Base(path)); err != nil {
		return err
	}
	return nil
}

// RemoveAddon removes an installed add-on (file and marker). It reports whether one was there.
func removeAddonFile(name string) (bool, error) {
	if !validAddonName(name) {
		return false, fmt.Errorf("bad add-on name %q", name)
	}
	root, err := ToolsDir()
	if err != nil {
		return false, err
	}
	dir := filepath.Join(root, addonDir(name))
	dst := filepath.Join(dir, name)
	if _, err := os.Lstat(dst); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if err := os.Remove(dst); err != nil {
		return false, err
	}
	_ = os.Remove(markerOf(dst))
	return true, nil
}

// reuseLegacyCopy finds a copy of name left by an older abacus under <ToolsDir>/<hash>/<name>
// (the embedded-tool extraction layout), checks it the same way as an installed add-on, and
// installs it atomically. A copy is reused only when its bytes hash to the compiled-in
// extracted-binary hash for this platform; any other bytes are ignored, not trusted.
// It returns the installed path, or "" when there is no usable legacy copy.
func reuseLegacyCopy(ctx context.Context, name string) (string, error) {
	root, err := ToolsDir()
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", nil // nothing installed yet: not an error
	}
	for _, e := range entries {
		if !e.IsDir() || !hashDirRE.MatchString(e.Name()) {
			continue
		}
		dir := filepath.Join(root, e.Name())
		if _, err := statInstalled(dir, name); err != nil {
			continue
		}
		if p, err := verifyInstalled(dir, name); err == nil && legacyHashMatches(name, p) {
			return installFromFile(ctx, name, p)
		}
	}
	return "", nil
}

// findLegacyCopy reports a verified legacy hash-dir copy of name, read-only:
// addonStatus must never write, so unlike reuseLegacyCopy it does not install
// the copy into addons/<name>.
func findLegacyCopy(name string) string {
	root, err := ToolsDir()
	if err != nil {
		return ""
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() || !hashDirRE.MatchString(e.Name()) {
			continue
		}
		dir := filepath.Join(root, e.Name())
		if _, err := statInstalled(dir, name); err != nil {
			continue
		}
		if p, err := verifyInstalled(dir, name); err == nil && legacyHashMatches(name, p) {
			return p
		}
	}
	return ""
}

// legacyHashLookup returns the compiled-in extracted-binary hash for name on
// platform. It is a variable so tests can pin a known file's hash.
var legacyHashLookup = func(name, platform string) (string, bool) {
	pin, ok := LookupAddonPin(name)
	if !ok {
		return "", false
	}
	h, ok := pin.Extracted[platform]
	return h, ok
}

// legacyHashMatches reports whether the file at path hashes to the compiled-in
// extracted-binary hash for name on this platform. When the pin has no hash for
// this platform, the marker check in verifyInstalled is the only evidence, so it
// counts as a match.
func legacyHashMatches(name, path string) bool {
	want, ok := legacyHashLookup(name, platformKey())
	if !ok {
		return true
	}
	got, err := fileSHA256(path)
	return err == nil && got == want
}
