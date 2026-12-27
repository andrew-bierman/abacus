package core_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// BenchmarkDiscoveryNestedRoots scans a folder named together with a folder inside it.
func BenchmarkDiscoveryNestedRoots(b *testing.B) {
	root := b.TempDir()
	for i := range 400 {
		if err := os.MkdirAll(filepath.Join(root, "in", fmt.Sprintf("g%d", i%20), fmt.Sprintf("f%d", i)), 0o755); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		core.DiscoverProjects([]string{root, filepath.Join(root, "in")}, nil)
	}
}

// BenchmarkDiscoveryScanRules applies a full list of exclude patterns to a full list of projects.
func BenchmarkDiscoveryScanRules(b *testing.B) {
	var disc core.ProjectDiscovery
	for i := range core.MaxProjects {
		disc.Projects = append(disc.Projects, core.Project{Dir: fmt.Sprintf("/home/fixture-user/Code/group-%d/sub/proj-%d", i%40, i)})
	}
	for _, kind := range []string{"path", "name", "glob"} {
		var r core.ScanRules
		for i := range core.MaxScanRules {
			r.Exclude = append(r.Exclude, map[string]string{
				"path": fmt.Sprintf("/home/fixture-user/Code/old-%d", i),
				"name": fmt.Sprintf("old-%d", i),
				"glob": fmt.Sprintf("/home/fixture-user/Code/old-%d/*", i),
			}[kind])
		}
		b.Run(kind, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if d := r.Apply(disc); len(d.Projects) != core.MaxProjects {
					b.Fatal(len(d.Projects))
				}
			}
		})
	}
}

// BenchmarkDiscoveryMerge merges 1,000 workspaces of 25 tasks.
func BenchmarkDiscoveryMerge(b *testing.B) {
	reads := mergeReads(1000, 25)
	b.ReportAllocs()
	for b.Loop() {
		if s := core.MergeProjects(reads); len(s.Issues) != 25000 {
			b.Fatal(len(s.Issues))
		}
	}
}

func mergeReads(projects, tasks int) []core.ProjectRead {
	issues := make([]core.TaskIssue, tasks)
	for i := range issues {
		issues[i] = core.TaskIssue{ID: fmt.Sprintf("t-%d", i), Title: "one", Status: "open"}
	}
	reads := make([]core.ProjectRead, projects)
	for i := range reads {
		reads[i] = core.ProjectRead{Project: core.Project{Name: fmt.Sprintf("w%04d", i)}, Snapshot: core.TaskSnapshot{ReadAt: time.Unix(1, 0), Issues: issues}}
	}
	return reads
}
