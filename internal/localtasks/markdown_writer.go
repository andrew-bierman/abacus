package localtasks

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// ErrMarkdownTaskNotFound indicates no checklist task matched the requested target.
var ErrMarkdownTaskNotFound = errors.New("markdown task not found")

// MarkdownTask describes one checklist task item inside a Markdown file (e.g. TASKS.md / TODO.md).
type MarkdownTask struct {
	// Index is the 1-based ordinal among checklist items in the file (matches parseChecklistMarkdown).
	Index int
	// ID is "<stem>-<Index>", matching the ID produced by ParseMarkdown for checklist files.
	ID string
	// Line is the 1-based line number in the file.
	Line int
	// Title is the sanitized task title text after the checkbox prefix.
	Title string
	// Done reports whether the checkbox is checked ([x] or [X]).
	Done bool
	// Indent preserves the leading whitespace before the bullet character.
	Indent string
	// Bullet preserves the list marker ('-' or '*').
	Bullet byte
}

// AddTaskOptions configures how AddMarkdownTask inserts a new checklist task.
type AddTaskOptions struct {
	// Section optionally targets a Markdown heading (e.g. "Next", "## In Progress").
	// When matched, the new item is inserted at the end of that section before the next heading.
	Section string
	// CreateSection appends a new "## <Section>" heading when Section is non-empty and not found.
	CreateSection bool
	// Done writes "- [x]" when true and "- [ ]" when false.
	Done bool
	// Indent optionally overrides leading whitespace before the bullet.
	Indent string
	// Bullet optionally overrides the list bullet ('-' or '*'); defaults to matching existing items or '-'.
	Bullet byte
}

// UpdateTaskOptions specifies fields to update on an existing checklist task.
// Nil fields are left unchanged.
type UpdateTaskOptions struct {
	Title *string
	Done  *bool
}

// TicketUpdateOptions updates YAML frontmatter metadata on a tk-style Markdown ticket
// while preserving frontmatter ordering, comments, unknown keys, and Markdown body byte-for-byte.
type TicketUpdateOptions struct {
	Status    *string
	Title     *string
	Priority  *int
	Assignee  *string
	UpdatedAt *time.Time
}

type parsedChecklistLine struct {
	task       MarkdownTask
	lineIdx    int // 0-based index in lines slice
	rawTitle   string
	checkChar  byte // ' ', 'x', or 'X'
	afterCheck string
}

type mdDoc struct {
	lines        []string
	lineEnding   string
	trailingNL   bool
	fmEndLine    int // exclusive 0-based line index of YAML frontmatter (0 if none)
	checklist    []parsedChecklistLine
	defaultStem  string
	defaultStyle byte
}

// ParseMarkdownChecklist extracts all checklist tasks (- [ ] / - [x] / * [ ] / * [x])
// from data, ignoring YAML frontmatter and fenced code blocks.
func ParseMarkdownChecklist(path string, data []byte) []MarkdownTask {
	doc := parseMDDocument(path, data)
	out := make([]MarkdownTask, 0, len(doc.checklist))
	for _, entry := range doc.checklist {
		out = append(out, entry.task)
	}
	return out
}

// ToggleMarkdownTask atomically flips the checkbox state (- [ ] <-> - [x]) of target
// in path, preserving YAML frontmatter, fenced code blocks, indentation, bullet style,
// line endings, and file permissions.
//
// target may be a task ID ("TASKS-2"), 1-based ordinal ("2" or "#2"), or exact title.
func ToggleMarkdownTask(path string, target string) (MarkdownTask, error) {
	data, perm, err := readTargetMarkdown(path)
	if err != nil {
		return MarkdownTask{}, err
	}
	doc := parseMDDocument(path, data)
	idx, err := doc.resolveTarget(target)
	if err != nil {
		return MarkdownTask{}, err
	}

	entry := &doc.checklist[idx]
	nextDone := !entry.task.Done
	doc.applyTaskMutation(entry, nextDone, entry.rawTitle)

	if err := writeFileAtomic(path, doc.render(), perm); err != nil {
		return MarkdownTask{}, err
	}
	return entry.task, nil
}

// SetMarkdownTaskDone atomically sets the checkbox state of target in path to done.
// If the task is already in the requested state, the file is left untouched.
func SetMarkdownTaskDone(path string, target string, done bool) (MarkdownTask, error) {
	return UpdateMarkdownTask(path, target, UpdateTaskOptions{Done: &done})
}

// UpdateMarkdownTask atomically updates the checked state and/or title of target in path,
// preserving frontmatter, surrounding formatting, bullet style, indentation, and line endings.
func UpdateMarkdownTask(path string, target string, opts UpdateTaskOptions) (MarkdownTask, error) {
	if opts.Title == nil && opts.Done == nil {
		return MarkdownTask{}, errors.New("markdown task update requires Title or Done")
	}

	data, perm, err := readTargetMarkdown(path)
	if err != nil {
		return MarkdownTask{}, err
	}
	doc := parseMDDocument(path, data)
	idx, err := doc.resolveTarget(target)
	if err != nil {
		return MarkdownTask{}, err
	}

	entry := &doc.checklist[idx]
	newDone := entry.task.Done
	if opts.Done != nil {
		newDone = *opts.Done
	}
	newRawTitle := entry.rawTitle
	if opts.Title != nil {
		clean := sanitizeSingleLineTitle(*opts.Title)
		if clean == "" {
			return MarkdownTask{}, errors.New("markdown task title cannot be empty")
		}
		newRawTitle = clean
	}

	if newDone == entry.task.Done && newRawTitle == entry.rawTitle {
		return entry.task, nil
	}

	doc.applyTaskMutation(entry, newDone, newRawTitle)
	if err := writeFileAtomic(path, doc.render(), perm); err != nil {
		return MarkdownTask{}, err
	}
	return entry.task, nil
}

// AddMarkdownTask atomically adds a checklist task to path (creating path if it does not exist),
// preserving YAML frontmatter, indentation, bullet style, section structure, and line endings.
func AddMarkdownTask(path string, title string, opts AddTaskOptions) (MarkdownTask, error) {
	if err := validateWritePath(path); err != nil {
		return MarkdownTask{}, err
	}
	cleanTitle := sanitizeSingleLineTitle(title)
	if cleanTitle == "" {
		return MarkdownTask{}, errors.New("markdown task title cannot be empty")
	}
	if opts.Bullet != 0 && opts.Bullet != '-' && opts.Bullet != '*' {
		return MarkdownTask{}, fmt.Errorf("unsupported markdown bullet %q (expected '-' or '*')", opts.Bullet)
	}

	var data []byte
	perm := os.FileMode(0o644)
	info, statErr := os.Stat(path)
	if statErr == nil {
		if info.IsDir() {
			return MarkdownTask{}, fmt.Errorf("%s is a directory", path)
		}
		perm = info.Mode().Perm()
		var readErr error
		data, readErr = readBoundedFile(path, maxTotalSize)
		if readErr != nil {
			return MarkdownTask{}, readErr
		}
	} else if !os.IsNotExist(statErr) {
		return MarkdownTask{}, statErr
	}

	doc := parseMDDocument(path, data)
	bullet := opts.Bullet
	if bullet == 0 {
		bullet = doc.defaultStyle
	}
	checkbox := "[ ]"
	if opts.Done {
		checkbox = "[x]"
	}
	indent := sanitizeIndent(opts.Indent)
	newLine := fmt.Sprintf("%s%c %s %s", indent, bullet, checkbox, cleanTitle)

	insertAt := doc.chooseInsertLine(opts)
	if insertAt == -1 {
		// Section requested with CreateSection=true and not yet present.
		heading := formatSectionHeading(opts.Section)
		if len(doc.lines) == 0 {
			doc.lines = []string{heading, "", newLine}
			doc.trailingNL = true
		} else {
			if strings.TrimSpace(doc.lines[len(doc.lines)-1]) != "" {
				doc.lines = append(doc.lines, "")
			}
			doc.lines = append(doc.lines, heading, "", newLine)
		}
	} else if len(doc.lines) == 0 {
		doc.lines = []string{newLine}
		doc.trailingNL = true
	} else {
		doc.lines = insertLineAt(doc.lines, insertAt, newLine)
	}

	rendered := doc.render()
	if err := writeFileAtomic(path, rendered, perm); err != nil {
		return MarkdownTask{}, err
	}

	updatedDoc := parseMDDocument(path, rendered)
	// Locate the newly added task by matching the inserted line position if known,
	// falling back to the last matching title.
	targetLine := insertAt + 1
	if insertAt < 0 {
		targetLine = len(updatedDoc.lines)
	}
	for _, entry := range updatedDoc.checklist {
		if entry.task.Line == targetLine {
			return entry.task, nil
		}
	}
	for i := len(updatedDoc.checklist) - 1; i >= 0; i-- {
		if updatedDoc.checklist[i].task.Title == cleanTitle && updatedDoc.checklist[i].task.Done == opts.Done {
			return updatedDoc.checklist[i].task, nil
		}
	}
	return MarkdownTask{}, errors.New("added markdown task could not be verified")
}

// DeleteMarkdownTask atomically removes the checklist line matching target from path,
// preserving frontmatter, surrounding lines, and line endings.
func DeleteMarkdownTask(path string, target string) (MarkdownTask, error) {
	data, perm, err := readTargetMarkdown(path)
	if err != nil {
		return MarkdownTask{}, err
	}
	doc := parseMDDocument(path, data)
	idx, err := doc.resolveTarget(target)
	if err != nil {
		return MarkdownTask{}, err
	}
	removed := doc.checklist[idx]
	doc.lines = append(doc.lines[:removed.lineIdx], doc.lines[removed.lineIdx+1:]...)

	if err := writeFileAtomic(path, doc.render(), perm); err != nil {
		return MarkdownTask{}, err
	}
	return removed.task, nil
}

// UpdateTicketFrontmatter atomically updates selected YAML frontmatter keys on a tk-style
// Markdown ticket file while preserving frontmatter key order, comments, unknown keys,
// line endings, and the Markdown body byte-for-byte.
func UpdateTicketFrontmatter(path string, opts TicketUpdateOptions) error {
	if opts.Status == nil && opts.Title == nil && opts.Priority == nil && opts.Assignee == nil && opts.UpdatedAt == nil {
		return errors.New("ticket frontmatter update requires at least one field")
	}

	data, perm, err := readTargetMarkdown(path)
	if err != nil {
		return err
	}
	lineEnding := detectLineEnding(data)
	normalized := strings.ReplaceAll(string(data), "\r\n", "\n")

	fm, body, ok := splitFrontmatter(normalized)
	if !ok {
		return errors.New("markdown file does not have YAML frontmatter")
	}

	updates := make(map[string]string)
	var updateOrder []string
	setField := func(k, v string) {
		if _, exists := updates[k]; !exists {
			updateOrder = append(updateOrder, k)
		}
		updates[k] = v
	}

	if opts.Status != nil {
		setField("status", normalizeStatus(*opts.Status))
	}
	if opts.Title != nil {
		clean := sanitizeSingleLineTitle(*opts.Title)
		if clean == "" {
			return errors.New("ticket title cannot be empty")
		}
		setField("title", formatYAMLScalar(clean))
	}
	if opts.Priority != nil {
		setField("priority", strconv.Itoa(clampPriority(*opts.Priority)))
	}
	if opts.Assignee != nil {
		setField("assignee", formatYAMLScalar(sanitizeSingleLineTitle(*opts.Assignee)))
	}
	if opts.UpdatedAt != nil && !opts.UpdatedAt.IsZero() {
		setField("updated_at", opts.UpdatedAt.UTC().Format(time.RFC3339))
	}

	fmLines := strings.Split(fm, "\n")
	if fm == "" {
		fmLines = nil
	}
	replaced := make(map[string]bool, len(updates))

	for i, rawLine := range fmLines {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "- ") {
			continue
		}
		colon := strings.IndexByte(rawLine, ':')
		if colon <= 0 {
			continue
		}
		keyRaw := rawLine[:colon]
		keyLower := strings.ToLower(strings.TrimSpace(keyRaw))
		val, want := updates[keyLower]
		if !want {
			continue
		}
		fmLines[i] = fmt.Sprintf("%s: %s", keyRaw, val)
		replaced[keyLower] = true
	}

	for _, k := range updateOrder {
		if !replaced[k] {
			fmLines = append(fmLines, fmt.Sprintf("%s: %s", k, updates[k]))
		}
	}

	var rebuilt strings.Builder
	rebuilt.WriteString("---\n")
	rebuilt.WriteString(strings.Join(fmLines, "\n"))
	rebuilt.WriteString("\n---")
	if body != "" || strings.HasSuffix(normalized, "\n---\n") || strings.Contains(normalized[4:], "\n---\n") {
		rebuilt.WriteString("\n")
		rebuilt.WriteString(body)
	}

	out := rebuilt.String()
	if lineEnding == "\r\n" {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	return writeFileAtomic(path, []byte(out), perm)
}

func parseMDDocument(path string, data []byte) mdDoc {
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	lineEnding := detectLineEnding(data)
	normalized := strings.ReplaceAll(string(data), "\r\n", "\n")

	trailingNL := strings.HasSuffix(normalized, "\n")
	var lines []string
	if len(normalized) > 0 {
		trimmedTail := normalized
		if trailingNL {
			trimmedTail = normalized[:len(normalized)-1]
		}
		lines = strings.Split(trimmedTail, "\n")
	}

	fmEnd := detectFrontmatterEndLine(lines)

	doc := mdDoc{
		lines:        lines,
		lineEnding:   lineEnding,
		trailingNL:   trailingNL,
		fmEndLine:    fmEnd,
		defaultStem:  core.Sanitize(stem),
		defaultStyle: '-',
	}

	inFence := false
	var fenceChar byte
	fenceLen := 0
	seenBullet := false
	idx := 0

	for i := fmEnd; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)

		if fc, fl, ok := parseFenceMarker(trimmed); ok {
			if !inFence {
				inFence = true
				fenceChar = fc
				fenceLen = fl
			} else if fc == fenceChar && fl >= fenceLen && isClosingFence(trimmed, fc) {
				inFence = false
				fenceChar = 0
				fenceLen = 0
			}
			continue
		}
		if inFence {
			continue
		}

		entry, ok := parseChecklistLine(line)
		if !ok {
			continue
		}
		if !seenBullet {
			doc.defaultStyle = entry.task.Bullet
			seenBullet = true
		}
		idx++
		entry.lineIdx = i
		entry.task.Index = idx
		entry.task.ID = fmt.Sprintf("%s-%d", doc.defaultStem, idx)
		entry.task.Line = i + 1
		doc.checklist = append(doc.checklist, entry)
	}

	return doc
}

func detectFrontmatterEndLine(lines []string) int {
	if len(lines) < 2 || lines[0] != "---" {
		return 0
	}
	for i := 1; i < len(lines); i++ {
		if lines[i] == "---" {
			return i + 1
		}
	}
	return 0
}

func parseFenceMarker(trimmed string) (byte, int, bool) {
	if len(trimmed) < 3 {
		return 0, 0, false
	}
	ch := trimmed[0]
	if ch != '`' && ch != '~' {
		return 0, 0, false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, false
	}
	return ch, n, true
}

func isClosingFence(trimmed string, ch byte) bool {
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != ch {
			return false
		}
	}
	return true
}

func parseChecklistLine(line string) (parsedChecklistLine, bool) {
	indentLen := 0
	for indentLen < len(line) && (line[indentLen] == ' ' || line[indentLen] == '\t') {
		indentLen++
	}
	rest := line[indentLen:]
	if len(rest) < 6 {
		return parsedChecklistLine{}, false
	}
	bullet := rest[0]
	if bullet != '-' && bullet != '*' {
		return parsedChecklistLine{}, false
	}
	if rest[1] != ' ' || rest[2] != '[' || rest[4] != ']' || rest[5] != ' ' {
		return parsedChecklistLine{}, false
	}
	checkChar := rest[3]
	if checkChar != ' ' && checkChar != 'x' && checkChar != 'X' {
		return parsedChecklistLine{}, false
	}

	rawAfter := rest[6:]
	trimmedTitle := strings.TrimSpace(rawAfter)
	if trimmedTitle == "" {
		return parsedChecklistLine{}, false
	}

	return parsedChecklistLine{
		task: MarkdownTask{
			Title:  core.Sanitize(trimmedTitle),
			Done:   checkChar == 'x' || checkChar == 'X',
			Indent: line[:indentLen],
			Bullet: bullet,
		},
		rawTitle:   trimmedTitle,
		checkChar:  checkChar,
		afterCheck: " ",
	}, true
}

func (d *mdDoc) resolveTarget(target string) (int, error) {
	q := strings.TrimSpace(target)
	if q == "" {
		return -1, fmt.Errorf("%w: empty target", ErrMarkdownTaskNotFound)
	}

	// 1. Exact ID match (case-insensitive stem, e.g. "TASKS-2" or "tasks-2").
	for i, entry := range d.checklist {
		if strings.EqualFold(entry.task.ID, q) {
			return i, nil
		}
	}

	// 2. 1-based ordinal ("2" or "#2").
	numStr := strings.TrimPrefix(q, "#")
	if n, err := strconv.Atoi(numStr); err == nil && n >= 1 && n <= len(d.checklist) {
		return n - 1, nil
	}

	// 3. Exact title match (trimmed).
	for i, entry := range d.checklist {
		if entry.task.Title == q || entry.rawTitle == q {
			return i, nil
		}
	}

	return -1, fmt.Errorf("%w: %q", ErrMarkdownTaskNotFound, target)
}

func (d *mdDoc) applyTaskMutation(entry *parsedChecklistLine, done bool, newRawTitle string) {
	checkChar := byte(' ')
	if done {
		checkChar = 'x'
	}
	d.lines[entry.lineIdx] = fmt.Sprintf("%s%c [%c] %s", entry.task.Indent, entry.task.Bullet, checkChar, newRawTitle)
	entry.checkChar = checkChar
	entry.rawTitle = newRawTitle
	entry.task.Done = done
	entry.task.Title = core.Sanitize(newRawTitle)
}

func (d *mdDoc) chooseInsertLine(opts AddTaskOptions) int {
	section := normalizeHeadingQuery(opts.Section)
	if section != "" {
		if start, end, found := d.findSectionBounds(section); found {
			// Prefer inserting right after the last checklist item in this section,
			// otherwise before trailing blank lines at the end of the section.
			lastChecklist := -1
			for _, entry := range d.checklist {
				if entry.lineIdx > start && entry.lineIdx < end {
					lastChecklist = entry.lineIdx
				}
			}
			if lastChecklist >= 0 {
				return lastChecklist + 1
			}
			pos := end
			for pos > start+1 && strings.TrimSpace(d.lines[pos-1]) == "" {
				pos--
			}
			return pos
		}
		if opts.CreateSection {
			return -1
		}
	}

	if len(d.checklist) > 0 {
		return d.checklist[len(d.checklist)-1].lineIdx + 1
	}
	// No existing checklist items: insert after trailing non-blank content (keeping frontmatter intact).
	pos := len(d.lines)
	for pos > d.fmEndLine && strings.TrimSpace(d.lines[pos-1]) == "" {
		pos--
	}
	return pos
}

func (d *mdDoc) findSectionBounds(want string) (start int, end int, found bool) {
	inFence := false
	var fenceChar byte
	fenceLen := 0
	sectionLevel := 0
	start = -1

	for i := d.fmEndLine; i < len(d.lines); i++ {
		trimmed := strings.TrimSpace(d.lines[i])
		if fc, fl, ok := parseFenceMarker(trimmed); ok {
			if !inFence {
				inFence = true
				fenceChar = fc
				fenceLen = fl
			} else if fc == fenceChar && fl >= fenceLen && isClosingFence(trimmed, fc) {
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}
		level, text, ok := parseATXHeading(trimmed)
		if !ok {
			continue
		}
		if start < 0 {
			if strings.EqualFold(text, want) {
				start = i
				sectionLevel = level
			}
		} else if level <= sectionLevel {
			return start, i, true
		}
	}
	if start >= 0 {
		return start, len(d.lines), true
	}
	return 0, 0, false
}

func parseATXHeading(trimmed string) (level int, text string, ok bool) {
	if !strings.HasPrefix(trimmed, "#") {
		return 0, "", false
	}
	for level < len(trimmed) && trimmed[level] == '#' {
		level++
	}
	if level == 0 || level > 6 || level >= len(trimmed) || trimmed[level] != ' ' {
		return 0, "", false
	}
	title := strings.TrimSpace(trimmed[level+1:])
	title = strings.TrimSpace(strings.TrimRight(title, "#"))
	if title == "" {
		return 0, "", false
	}
	return level, title, true
}

func normalizeHeadingQuery(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimLeft(s, "#")
	return strings.TrimSpace(s)
}

func formatSectionHeading(section string) string {
	trimmed := strings.TrimSpace(section)
	if strings.HasPrefix(trimmed, "#") {
		if _, _, ok := parseATXHeading(trimmed); ok {
			return trimmed
		}
	}
	return "## " + normalizeHeadingQuery(trimmed)
}

func (d *mdDoc) render() []byte {
	if len(d.lines) == 0 {
		return nil
	}
	var buf bytes.Buffer
	for i, line := range d.lines {
		if i > 0 {
			buf.WriteString(d.lineEnding)
		}
		buf.WriteString(line)
	}
	if d.trailingNL {
		buf.WriteString(d.lineEnding)
	}
	return buf.Bytes()
}

func insertLineAt(lines []string, idx int, line string) []string {
	if idx < 0 {
		idx = 0
	}
	if idx > len(lines) {
		idx = len(lines)
	}
	out := make([]string, 0, len(lines)+1)
	out = append(out, lines[:idx]...)
	out = append(out, line)
	out = append(out, lines[idx:]...)
	return out
}

func detectLineEnding(data []byte) string {
	if bytes.Contains(data, []byte("\r\n")) {
		return "\r\n"
	}
	return "\n"
}

func sanitizeSingleLineTitle(raw string) string {
	clean := core.Sanitize(raw)
	clean = strings.ReplaceAll(clean, "\r", " ")
	clean = strings.ReplaceAll(clean, "\n", " ")
	return strings.TrimSpace(clean)
}

func sanitizeIndent(raw string) string {
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		if raw[i] == ' ' || raw[i] == '\t' {
			b.WriteByte(raw[i])
		}
	}
	return b.String()
}

func formatYAMLScalar(s string) string {
	if s == "" {
		return `""`
	}
	needsQuote := strings.ContainsAny(s, ":#[]{},&*!|>'\"%@`") || strings.HasPrefix(s, "-") || strings.HasPrefix(s, " ") || strings.HasSuffix(s, " ")
	if needsQuote {
		return strconv.Quote(s)
	}
	return s
}

func validateWritePath(path string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("markdown task path is empty")
	}
	if strings.ContainsRune(path, 0) {
		return errors.New("markdown task path contains NUL byte")
	}
	return nil
}

func readTargetMarkdown(path string) ([]byte, os.FileMode, error) {
	if err := validateWritePath(path); err != nil {
		return nil, 0, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, 0, err
	}
	if info.IsDir() {
		return nil, 0, fmt.Errorf("%s is a directory", path)
	}
	data, err := readBoundedFile(path, maxTotalSize)
	if err != nil {
		return nil, 0, err
	}
	return data, info.Mode().Perm(), nil
}

// writeFileAtomic writes data via a temporary file in the same directory as path
// (never /tmp) followed by fsync and atomic rename, preserving perm.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create markdown task directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".abacus-md-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp markdown file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if perm == 0 {
		perm = 0o644
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp markdown file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp markdown file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp markdown file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp markdown file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("atomic replace %s: %w", filepath.Base(path), err)
	}
	cleanup = false
	return nil
}
