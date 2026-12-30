package repoaudit

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// maxFileBytes bounds every read so a hostile repository cannot exhaust memory or time.
const maxFileBytes = 2_000_000

// readIssue describes why a file could not be audited.
type readIssue struct {
	Code   string // missing, outside, nonregular, large, binary, unreadable
	Detail string
}

type cachedRead struct {
	data  []byte
	issue *readIssue
}

// vault confines reads to one repository root and never follows a link outside it.
type vault struct {
	root        string // absolute, as supplied (cleaned)
	realRoot    string // symlink-resolved root
	readCache   map[string]cachedRead
	existsCache map[string]bool
}

func newVault(repo string) (*vault, error) {
	if strings.TrimSpace(repo) == "" {
		return nil, errors.New("repository folder is empty")
	}
	abs, err := filepath.Abs(repo)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, errors.New("repository path is not a folder")
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	return &vault{
		root:        abs,
		realRoot:    real,
		readCache:   make(map[string]cachedRead, 16),
		existsCache: make(map[string]bool, 8),
	}, nil
}

// rel turns a repository-relative name into a clean slash path, refusing absolute paths,
// traversal and Windows-style separators rather than resolving them.
func safeRel(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsRune(name, '\x00') || strings.Contains(name, "\\") {
		return "", false
	}
	if filepath.IsAbs(name) || strings.HasPrefix(name, "/") {
		return "", false
	}
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(name)))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false
	}
	return clean, true
}

func within(top, p string) bool {
	if p == top {
		return true
	}
	if !strings.HasSuffix(top, string(filepath.Separator)) {
		top += string(filepath.Separator)
	}
	return strings.HasPrefix(p, top)
}

// read reads one regular text file inside the repository. It returns the content or a
// classified issue; it never returns partial hostile content on error.
func (v *vault) read(rel string) ([]byte, *readIssue) {
	clean, ok := safeRel(rel)
	if !ok {
		return nil, &readIssue{Code: "outside", Detail: "path leaves the repository"}
	}
	if v.readCache != nil {
		if c, hit := v.readCache[clean]; hit {
			return c.data, c.issue
		}
	}
	data, issue := v.readUncached(clean)
	if v.readCache != nil {
		v.readCache[clean] = cachedRead{data: data, issue: issue}
	}
	if v.existsCache != nil {
		if issue == nil {
			v.existsCache[clean] = true
		} else if issue.Code == "missing" || issue.Code == "outside" || issue.Code == "nonregular" {
			v.existsCache[clean] = false
		}
	}
	return data, issue
}

func (v *vault) readUncached(clean string) ([]byte, *readIssue) {
	full := filepath.Join(v.root, filepath.FromSlash(clean))
	li, err := os.Lstat(full)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, &readIssue{Code: "missing", Detail: "not present"}
		}
		return nil, &readIssue{Code: "unreadable", Detail: "cannot inspect the path"}
	}
	isLink := li.Mode()&os.ModeSymlink != 0
	if !isLink && !li.Mode().IsRegular() {
		return nil, &readIssue{Code: "nonregular", Detail: "not a regular file"}
	}
	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		if isLink {
			return nil, &readIssue{Code: "outside", Detail: "symbolic link does not resolve inside the repository"}
		}
		return nil, &readIssue{Code: "unreadable", Detail: "path cannot be resolved"}
	}
	if !within(v.realRoot, real) {
		return nil, &readIssue{Code: "outside", Detail: "symbolic link leaves the repository"}
	}
	fi := li
	if isLink {
		fi, err = os.Stat(real)
		if err != nil {
			return nil, &readIssue{Code: "unreadable", Detail: "cannot inspect the file"}
		}
		if !fi.Mode().IsRegular() {
			return nil, &readIssue{Code: "nonregular", Detail: "not a regular file"}
		}
	}
	if fi.Size() > maxFileBytes {
		return nil, &readIssue{Code: "large", Detail: "file is too large to audit safely"}
	}
	f, err := os.Open(real)
	if err != nil {
		return nil, &readIssue{Code: "unreadable", Detail: "cannot read the file"}
	}
	defer f.Close()
	data, err := readBoundedBytes(f, fi.Size(), maxFileBytes)
	if err != nil {
		return nil, &readIssue{Code: "unreadable", Detail: "cannot read the file"}
	}
	if len(data) > maxFileBytes {
		return nil, &readIssue{Code: "large", Detail: "file is too large to audit safely"}
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return nil, &readIssue{Code: "binary", Detail: "file is binary, not text"}
	}
	return data, nil
}

func readBoundedBytes(f *os.File, sizeHint, limit int64) ([]byte, error) {
	if sizeHint <= 0 {
		return io.ReadAll(io.LimitReader(f, limit+1))
	}
	buf := make([]byte, 0, sizeHint+1)
	r := io.LimitReader(f, limit+1)
	for {
		if len(buf) == cap(buf) {
			nextCap := cap(buf) * 2
			if int64(nextCap) > limit+1 {
				nextCap = int(limit + 1)
			}
			if nextCap <= cap(buf) {
				nextCap = cap(buf) + 1
			}
			grown := make([]byte, len(buf), nextCap)
			copy(grown, buf)
			buf = grown
		}
		n, err := r.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if int64(len(buf)) > limit {
			return buf, nil
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return buf, nil
			}
			return nil, err
		}
	}
}

// exists reports whether a repository-relative path is present as a regular file inside the repo.
func (v *vault) exists(rel string) bool {
	clean, ok := safeRel(rel)
	if !ok {
		return false
	}
	if v.existsCache != nil {
		if res, hit := v.existsCache[clean]; hit {
			return res
		}
	}
	res := v.existsUncached(clean)
	if v.existsCache != nil {
		v.existsCache[clean] = res
	}
	return res
}

func (v *vault) existsUncached(clean string) bool {
	full := filepath.Join(v.root, filepath.FromSlash(clean))
	li, err := os.Lstat(full)
	if err != nil {
		return false
	}
	isLink := li.Mode()&os.ModeSymlink != 0
	if !isLink && !li.Mode().IsRegular() {
		return false
	}
	real, err := filepath.EvalSymlinks(full)
	if err != nil || !within(v.realRoot, real) {
		return false
	}
	if !isLink {
		return true
	}
	fi, err := os.Stat(real)
	return err == nil && fi.Mode().IsRegular()
}

// lineText returns bounded lines so huge single lines cannot make scanning slow.
func lineText(data []byte, maxLine int) []string {
	if maxLine <= 0 {
		maxLine = 4000
	}
	s := string(data)
	if strings.IndexByte(s, '\r') >= 0 {
		s = strings.ReplaceAll(s, "\r\n", "\n")
		s = strings.ReplaceAll(s, "\r", "\n")
	}
	lines := make([]string, 0, strings.Count(s, "\n")+1)
	rest := s
	for {
		line, after, hasNL := strings.Cut(rest, "\n")
		if len(line) > maxLine {
			line = line[:maxLine]
		}
		lines = append(lines, line)
		if !hasNL {
			break
		}
		rest = after
	}
	return lines
}

// displayPath is a safe path for messages, keeping it short and control-free.
func displayPath(rel string) string {
	rel = cleanText(rel)
	if len(rel) > 160 {
		rel = rel[:157] + "..."
	}
	return rel
}
