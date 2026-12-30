// Package localtasks reads local task folders and files (tk-style Markdown tickets,
// tasks.json, tasks.jsonl, and Markdown task checklists) in pure Go with zero external
// binaries, implementing Abacus core task interfaces.
package localtasks

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	maxFiles     = 4096
	maxTotalSize = 64 << 20 // 64 MiB
)

// SourceKind identifies how local tasks were discovered at a path.
type SourceKind string

const (
	KindTicketsDir SourceKind = "tickets-dir"
	KindTasksDir   SourceKind = "tasks-dir"
	KindJSONFile   SourceKind = "json-file"
	KindJSONLFile  SourceKind = "jsonl-file"
	KindMarkdown   SourceKind = "markdown-file"
)

// Discovery describes the resolved root, kind, and task files for a path.
type Discovery struct {
	Root  string
	Name  string
	Kind  SourceKind
	Files []string
}

// ErrNoLocalTasks indicates no supported local task source was found at the path.
var ErrNoLocalTasks = errors.New("no local tasks found")

// HasTasks reports whether path points to a supported local task file or folder.
func HasTasks(path string) bool {
	_, err := Discover(path)
	return err == nil
}

// Discover inspects path (a directory or file) and returns the discovered local task files.
func Discover(path string) (Discovery, error) {
	if strings.TrimSpace(path) == "" {
		return Discovery{}, ErrNoLocalTasks
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return Discovery{}, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return Discovery{}, err
	}

	if !info.IsDir() {
		kind, ok := fileKind(abs)
		if !ok {
			return Discovery{}, ErrNoLocalTasks
		}
		dir := filepath.Dir(abs)
		return Discovery{
			Root:  dir,
			Name:  filepath.Base(dir),
			Kind:  kind,
			Files: []string{abs},
		}, nil
	}

	name := filepath.Base(abs)

	// 1. tk-style .tickets/ directory
	if files, ok := collectDirFiles(filepath.Join(abs, ".tickets"), isMarkdownOrJSON); ok {
		return Discovery{Root: abs, Name: name, Kind: KindTicketsDir, Files: files}, nil
	}

	// 2. Explicit JSON/JSONL manifests at root or .abacus/
	for _, rel := range []string{
		"tasks.json",
		"tasks.jsonl",
		filepath.Join(".abacus", "tasks.json"),
		filepath.Join(".abacus", "tasks.jsonl"),
	} {
		candidate := filepath.Join(abs, rel)
		if fi, err := os.Stat(candidate); err == nil && fi.Mode().IsRegular() {
			kind, _ := fileKind(candidate)
			return Discovery{Root: abs, Name: name, Kind: kind, Files: []string{candidate}}, nil
		}
	}

	// 3. tasks/ subdirectory
	if files, ok := collectDirFiles(filepath.Join(abs, "tasks"), isMarkdownOrJSON); ok {
		return Discovery{Root: abs, Name: name, Kind: KindTasksDir, Files: files}, nil
	}

	// 4. Directory itself directly holds .md/.json/.jsonl task files (e.g. user picked .tickets directly)
	if files, ok := collectDirFiles(abs, isMarkdownOrJSON); ok {
		kind := KindTasksDir
		if filepath.Base(abs) == ".tickets" {
			kind = KindTicketsDir
		}
		return Discovery{Root: abs, Name: name, Kind: kind, Files: files}, nil
	}

	return Discovery{}, ErrNoLocalTasks
}

func fileKind(path string) (SourceKind, bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		return KindJSONFile, true
	case ".jsonl", ".ndjson":
		return KindJSONLFile, true
	case ".md", ".markdown":
		return KindMarkdown, true
	default:
		return "", false
	}
}

func isMarkdownOrJSON(name string) bool {
	if strings.HasPrefix(name, ".") {
		return false
	}
	_, ok := fileKind(name)
	return ok
}

func collectDirFiles(dir string, match func(string) bool) ([]string, bool) {
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		return nil, false
	}
	var files []string
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if p != dir && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !match(d.Name()) {
			return nil
		}
		files = append(files, p)
		if len(files) >= maxFiles {
			return fs.SkipAll
		}
		return nil
	})
	if err != nil || len(files) == 0 {
		return nil, false
	}
	slices.Sort(files)
	return files, true
}
