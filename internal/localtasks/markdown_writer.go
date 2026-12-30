package localtasks

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/andrew-bierman/abacus/internal/core"
)

// ChecklistItem describes one checklist task line in a Markdown task file (TASKS.md / TODO.md).
type ChecklistItem struct {
	ID     string // Matches ParseMarkdown checklist ID (<stem>-<1-based index>)
	Index  int    // 1-based checklist item index in the document body
	Title  string // Sanitized task title
	Done   bool   // True when checked ([x] or [X])
	Indent string // Leading indentation before the bullet
	Bullet byte   // '-' or '*'
	Line   int    // 1-based line number in the file
}

// AddChecklistOption configures AddChecklistTask.
type AddChecklistOption func(*addChecklistConfig) error

type addChecklistConfig struct {
	done      bool
	bullet    byte
	hasIndent bool
	indent    string
}

// WithAddDone sets whether a newly added checklist item starts checked ([x]) instead of open ([ ]).
func WithAddDone(done bool) AddChecklistOption {
	return func(cfg *addChecklistConfig) error {
		cfg.done = done
		return nil
	}
}

// WithAddBullet overrides the bullet character ('-' or '*') for AddChecklistTask.
func WithAddBullet(bullet byte) AddChecklistOption {
	return func(cfg *addChecklistConfig) error {
		if bullet != '-' && bullet != '*' {
			return fmt.Errorf("unsupported Markdown checklist bullet %q (expected '-' or '*')", bullet)
		}
		cfg.bullet = bullet
		return nil
	}
}

// WithAddIndent overrides the leading whitespace indentation for AddChecklistTask.
func WithAddIndent(indent string) AddChecklistOption {
	return func(cfg *addChecklistConfig) error {
		for i := 0; i < len(indent); i++ {
			if indent[i] != ' ' && indent[i] != '\t' {
				return fmt.Errorf("checklist indent must contain only spaces or tabs")
			}
		}
		cfg.hasIndent = true
		cfg.indent = indent
		return nil
	}
}

var (
	writerLocksMu sync.Mutex
	writerLocks   = make(map[string]*sync.Mutex)
)

func lockPath(path string) func() {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	writerLocksMu.Lock()
	mu := writerLocks[abs]
	if mu == nil {
		mu = &sync.Mutex{}
		writerLocks[abs] = mu
	}
	writerLocksMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

type rawLine struct {
	text string
	eol  string
}

type parsedChecklistLine struct {
	item       ChecklistItem
	lineIdx    int
	boxByteIdx int
	titleStart int
}

// ListChecklistTasks parses checklist items from path (after any YAML frontmatter)
// without modifying the file.
func ListChecklistTasks(path string) ([]ChecklistItem, error) {
	cleanPath, err := validateMarkdownPath(path)
	if err != nil {
		return nil, err
	}
	data, _, err := readMarkdownFile(cleanPath)
	if err != nil {
		return nil, err
	}
	doc := parseChecklistDoc(cleanPath, data)
	out := make([]ChecklistItem, len(doc.items))
	for i, it := range doc.items {
		out[i] = it.item
	}
	return out, nil
}

// ToggleChecklistTask toggles a checklist item between [ ] and [x] in path using
// an atomic temp-file + rename write, preserving frontmatter, indentation, bullet
// style, line endings, and trailing newline. Target may be the item ID (e.g. "TODO-1"),
// unique exact title, or 1-based index ("1" or "#1").
func ToggleChecklistTask(path, target string) (ChecklistItem, error) {
	return editChecklistTask(path, target, func(lines []rawLine, found *parsedChecklistLine) (ChecklistItem, bool, error) {
		nextDone := !found.item.Done
		nextChar := byte('x')
		if !nextDone {
			nextChar = ' '
		}
		b := []byte(lines[found.lineIdx].text)
		b[found.boxByteIdx] = nextChar
		lines[found.lineIdx].text = string(b)
		updated := found.item
		updated.Done = nextDone
		return updated, true, nil
	})
}

// SetChecklistTaskDone sets a checklist item's checked state ([ ] or [x]) atomically,
// preserving frontmatter, indentation, bullet style, line endings, and trailing newline.
func SetChecklistTaskDone(path, target string, done bool) (ChecklistItem, error) {
	return editChecklistTask(path, target, func(lines []rawLine, found *parsedChecklistLine) (ChecklistItem, bool, error) {
		if found.item.Done == done {
			return found.item, false, nil
		}
		nextChar := byte('x')
		if !done {
			nextChar = ' '
		}
		b := []byte(lines[found.lineIdx].text)
		b[found.boxByteIdx] = nextChar
		lines[found.lineIdx].text = string(b)
		updated := found.item
		updated.Done = done
		return updated, true, nil
	})
}

// RetitleChecklistTask replaces a checklist item's title atomically while preserving
// frontmatter, indentation, bullet style, checkbox state, line endings, and trailing newline.
func RetitleChecklistTask(path, target, newTitle string) (ChecklistItem, error) {
	cleanTitle := core.Sanitize(strings.TrimSpace(newTitle))
	if cleanTitle == "" {
		return ChecklistItem{}, errors.New("checklist task title cannot be empty")
	}
	return editChecklistTask(path, target, func(lines []rawLine, found *parsedChecklistLine) (ChecklistItem, bool, error) {
		if found.item.Title == cleanTitle {
			return found.item, false, nil
		}
		oldText := lines[found.lineIdx].text
		lines[found.lineIdx].text = oldText[:found.titleStart] + cleanTitle
		updated := found.item
		updated.Title = cleanTitle
		return updated, true, nil
	})
}

// AddChecklistTask appends a checklist item to path using an atomic temp-file + rename
// write. Existing frontmatter, indentation, bullet style, line endings, and trailing
// newline are preserved; when path does not exist yet (in an existing directory), it is
// created with 0644 permissions.
func AddChecklistTask(path, title string, opts ...AddChecklistOption) (ChecklistItem, error) {
	cleanPath, err := validateMarkdownPath(path)
	if err != nil {
		return ChecklistItem{}, err
	}
	cleanTitle := core.Sanitize(strings.TrimSpace(title))
	if cleanTitle == "" {
		return ChecklistItem{}, errors.New("checklist task title cannot be empty")
	}
	var cfg addChecklistConfig
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if err := opt(&cfg); err != nil {
			return ChecklistItem{}, err
		}
	}

	unlock := lockPath(cleanPath)
	defer unlock()

	data, mode, err := readMarkdownFile(cleanPath)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return ChecklistItem{}, err
		}
		data = nil
		mode = 0o644
	}

	doc := parseChecklistDoc(cleanPath, data)
	bullet := cfg.bullet
	if bullet == 0 {
		bullet = doc.preferredBullet()
	}
	indent := cfg.indent
	if !cfg.hasIndent {
		indent = doc.preferredIndent()
	}
	box := " "
	if cfg.done {
		box = "x"
	}
	newLineText := fmt.Sprintf("%s%c [%s] %s", indent, bullet, box, cleanTitle)

	var insertIdx int
	if len(doc.items) > 0 {
		insertIdx = doc.items[len(doc.items)-1].lineIdx + 1
		// Do not split the last item from the indented notes under it.
		for insertIdx < len(doc.lines) && isContinuation(doc.lines[insertIdx].text, indent) {
			insertIdx++
		}
	} else {
		insertIdx = len(doc.lines)
	}

	var updatedLines []rawLine
	if len(doc.lines) == 0 {
		updatedLines = []rawLine{{text: newLineText, eol: doc.defaultEOL}}
	} else {
		updatedLines = make([]rawLine, 0, len(doc.lines)+1)
		updatedLines = append(updatedLines, doc.lines[:insertIdx]...)
		if insertIdx == len(doc.lines) && doc.lines[insertIdx-1].eol == "" {
			// Original file had no trailing newline: terminate previous last line with defaultEOL
			// and keep the newly added last line without a trailing newline.
			updatedLines[insertIdx-1].eol = doc.defaultEOL
			updatedLines = append(updatedLines, rawLine{text: newLineText, eol: ""})
		} else {
			eol := doc.defaultEOL
			if insertIdx > 0 && doc.lines[insertIdx-1].eol != "" {
				eol = doc.lines[insertIdx-1].eol
			}
			updatedLines = append(updatedLines, rawLine{text: newLineText, eol: eol})
			updatedLines = append(updatedLines, doc.lines[insertIdx:]...)
		}
	}

	if err := writeFileAtomic(cleanPath, joinRawLines(updatedLines), mode); err != nil {
		return ChecklistItem{}, err
	}

	newIndex := len(doc.items) + 1
	return ChecklistItem{
		ID:     fmt.Sprintf("%s-%d", doc.stem, newIndex),
		Index:  newIndex,
		Title:  cleanTitle,
		Done:   cfg.done,
		Indent: indent,
		Bullet: bullet,
		Line:   insertIdx + 1,
	}, nil
}

func isContinuation(line, indent string) bool {
	rest := strings.TrimLeft(line, " \t")
	return rest != "" && len(line)-len(rest) > len(indent)
}

func editChecklistTask(
	path string,
	target string,
	mutate func(lines []rawLine, found *parsedChecklistLine) (ChecklistItem, bool, error),
) (ChecklistItem, error) {
	cleanPath, err := validateMarkdownPath(path)
	if err != nil {
		return ChecklistItem{}, err
	}
	trimmedTarget := strings.TrimSpace(target)
	if trimmedTarget == "" {
		return ChecklistItem{}, errors.New("checklist target is required")
	}

	unlock := lockPath(cleanPath)
	defer unlock()

	data, mode, err := readMarkdownFile(cleanPath)
	if err != nil {
		return ChecklistItem{}, err
	}
	doc := parseChecklistDoc(cleanPath, data)
	found, err := doc.findTarget(trimmedTarget)
	if err != nil {
		return ChecklistItem{}, err
	}
	updated, changed, err := mutate(doc.lines, found)
	if err != nil {
		return ChecklistItem{}, err
	}
	if changed {
		if err := writeFileAtomic(cleanPath, joinRawLines(doc.lines), mode); err != nil {
			return ChecklistItem{}, err
		}
	}
	return updated, nil
}

func validateMarkdownPath(path string) (string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" || strings.ContainsRune(trimmed, '\x00') {
		return "", errors.New("invalid Markdown task file path")
	}
	return filepath.Clean(trimmed), nil
}

func readMarkdownFile(path string) ([]byte, os.FileMode, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, 0, err
	}
	if fi.IsDir() {
		return nil, 0, fmt.Errorf("%s is a directory", path)
	}
	if fi.Size() > maxTotalSize {
		return nil, 0, fmt.Errorf("file exceeds %d MiB limit", maxTotalSize>>20)
	}
	sizeHint := int64(0)
	if fi.Mode().IsRegular() {
		sizeHint = fi.Size()
	}
	data, err := readBoundedFileSize(path, sizeHint, maxTotalSize)
	if err != nil {
		return nil, 0, err
	}
	return data, fi.Mode().Perm(), nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	// Write through a symlinked task file instead of replacing the link.
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	tmp, err := os.CreateTemp(dir, "."+base+".tmp*")
	if err != nil {
		return fmt.Errorf("create temp file for %s: %w", base, err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file for %s: %w", base, err)
	}
	if mode != 0 {
		if err := tmp.Chmod(mode); err != nil {
			_ = tmp.Close()
			return fmt.Errorf("chmod temp file for %s: %w", base, err)
		}
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file for %s: %w", base, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file for %s: %w", base, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename temp file to %s: %w", base, err)
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

type checklistDoc struct {
	path       string
	stem       string
	lines      []rawLine
	defaultEOL string
	bodyStart  int
	items      []parsedChecklistLine
}

func parseChecklistDoc(path string, data []byte) checklistDoc {
	stem := core.Sanitize(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	lines := splitRawLines(string(data))
	bodyStart := detectFrontmatterEnd(lines)
	defaultEOL := detectDefaultEOL(lines, bodyStart)

	var items []parsedChecklistLine
	idx := 0
	for i := bodyStart; i < len(lines); i++ {
		text, skipped := lines[i].text, 0
		if i == 0 && strings.HasPrefix(text, "\ufeff") {
			text, skipped = text[len("\ufeff"):], len("\ufeff")
		}
		parsed, ok := parseChecklistLine(text)
		if !ok {
			continue
		}
		parsed.boxByteIdx += skipped
		parsed.titleStart += skipped
		idx++
		parsed.item.Index = idx
		parsed.item.ID = stem + "-" + strconv.Itoa(idx)
		parsed.item.Line = i + 1
		parsed.lineIdx = i
		items = append(items, parsed)
	}

	return checklistDoc{
		path:       path,
		stem:       stem,
		lines:      lines,
		defaultEOL: defaultEOL,
		bodyStart:  bodyStart,
		items:      items,
	}
}

func (d checklistDoc) preferredBullet() byte {
	var dashes, stars int
	var first byte
	for _, it := range d.items {
		if first == 0 {
			first = it.item.Bullet
		}
		switch it.item.Bullet {
		case '-':
			dashes++
		case '*':
			stars++
		}
	}
	if stars > dashes {
		return '*'
	}
	if dashes > stars {
		return '-'
	}
	if first != 0 {
		return first
	}
	return '-'
}

func (d checklistDoc) preferredIndent() string {
	if len(d.items) == 0 {
		return ""
	}
	best := d.items[0].item.Indent
	for _, it := range d.items[1:] {
		if len(it.item.Indent) < len(best) {
			best = it.item.Indent
		}
	}
	return best
}

func (d checklistDoc) findTarget(target string) (*parsedChecklistLine, error) {
	// 1. Exact ID match (e.g., "TASKS-2" or "TODO-1").
	for i := range d.items {
		if d.items[i].item.ID == target {
			return &d.items[i], nil
		}
	}

	// 2. Unique exact title match.
	cleanTarget := core.Sanitize(target)
	var titleMatches []*parsedChecklistLine
	for i := range d.items {
		if d.items[i].item.Title == cleanTarget {
			titleMatches = append(titleMatches, &d.items[i])
		}
	}
	if len(titleMatches) == 1 {
		return titleMatches[0], nil
	}
	if len(titleMatches) > 1 {
		return nil, fmt.Errorf("ambiguous checklist task title %q matches %d items", target, len(titleMatches))
	}

	// 3. 1-based ordinal index ("1" or "#1").
	indexStr := strings.TrimPrefix(target, "#")
	if n, err := strconv.Atoi(indexStr); err == nil && n >= 1 && n <= len(d.items) {
		return &d.items[n-1], nil
	}

	return nil, fmt.Errorf("checklist task %q not found in %s", target, filepath.Base(d.path))
}

func detectFrontmatterEnd(lines []rawLine) int {
	if len(lines) < 2 {
		return 0
	}
	first := strings.TrimPrefix(lines[0].text, "\xef\xbb\xbf")
	if first != "---" {
		return 0
	}
	for i := 1; i < len(lines); i++ {
		if lines[i].text == "---" {
			return i + 1
		}
	}
	return 0
}

func detectDefaultEOL(lines []rawLine, bodyStart int) string {
	for i := bodyStart; i < len(lines); i++ {
		if lines[i].eol != "" {
			return lines[i].eol
		}
	}
	for _, l := range lines {
		if l.eol != "" {
			return l.eol
		}
	}
	return "\n"
}

func splitRawLines(s string) []rawLine {
	if s == "" {
		return nil
	}
	lines := make([]rawLine, 0, strings.Count(s, "\n")+1)
	start := 0
	for i := 0; i < len(s); {
		switch s[i] {
		case '\r':
			eolLen := 1
			if i+1 < len(s) && s[i+1] == '\n' {
				eolLen = 2
			}
			lines = append(lines, rawLine{text: s[start:i], eol: s[i : i+eolLen]})
			i += eolLen
			start = i
		case '\n':
			lines = append(lines, rawLine{text: s[start:i], eol: "\n"})
			i++
			start = i
		default:
			i++
		}
	}
	if start < len(s) {
		lines = append(lines, rawLine{text: s[start:], eol: ""})
	}
	return lines
}

func joinRawLines(lines []rawLine) []byte {
	total := 0
	for _, l := range lines {
		total += len(l.text) + len(l.eol)
	}
	out := make([]byte, 0, total)
	for _, l := range lines {
		out = append(out, l.text...)
		out = append(out, l.eol...)
	}
	return out
}

func parseChecklistLine(line string) (parsedChecklistLine, bool) {
	indentLen := 0
	for indentLen < len(line) && (line[indentLen] == ' ' || line[indentLen] == '\t') {
		indentLen++
	}
	rest := line[indentLen:]
	if len(rest) < 7 {
		return parsedChecklistLine{}, false
	}
	bullet := rest[0]
	if (bullet != '-' && bullet != '*') || rest[1] != ' ' || rest[2] != '[' || rest[4] != ']' || (rest[5] != ' ' && rest[5] != '\t') {
		return parsedChecklistLine{}, false
	}
	var done bool
	switch rest[3] {
	case ' ':
		done = false
	case 'x', 'X':
		done = true
	default:
		return parsedChecklistLine{}, false
	}

	titleOffset := 6
	for titleOffset < len(rest) && (rest[titleOffset] == ' ' || rest[titleOffset] == '\t') {
		titleOffset++
	}
	title := core.Sanitize(strings.TrimSpace(rest[titleOffset:]))
	if title == "" {
		return parsedChecklistLine{}, false
	}

	return parsedChecklistLine{
		item: ChecklistItem{
			Title:  title,
			Done:   done,
			Indent: line[:indentLen],
			Bullet: bullet,
		},
		boxByteIdx: indentLen + 3,
		titleStart: indentLen + titleOffset,
	}, true
}
