package core_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// git can record both halves of a worktree link as relative paths (worktree.useRelativePaths, git 2.48).
// Such a worktree is its main checkout's tracker too, and only when the main checkout names it back.
func TestDiscoveryRelativeWorktreeLinks(t *testing.T) {
	root := t.TempDir()
	main := mkTracker(t, filepath.Join(root, "main"))
	for name, back := range map[string]string{"wt": "../../../../wt/.git", "forged": "../../../../other/.git"} {
		mkTracker(t, filepath.Join(root, name))
		meta := filepath.Join(main, ".git", "worktrees", name)
		if err := os.MkdirAll(meta, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name, ".git"), []byte("gitdir: ../main/.git/worktrees/"+name+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(meta, "gitdir"), []byte(back+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(names(core.DiscoverProjects([]string{root}, nil)), ","); got != "forged,main" {
		t.Errorf("projects %q", got)
	}
}

func TestDiscoveryScanRulePathsMatchWholeFolders(t *testing.T) {
	for _, c := range []struct {
		pat, dir string
		want     bool
	}{
		{"/c/wt", "/c/wt", true},
		{"/c/wt", "/c/wt/x/y", true},
		{"/c/wt/", "/c/wt/x", true},
		{"/c//wt/../wt", "/c/wt/x", true},
		{"/c/wt", "/c/wt2", false},
		{"/c/wt/x", "/c/wt", false},
		{"/", "/c/wt", true},
		{"/c/*", "/c/wt/x", true},
		{"/c/*/z", "/c/wt/x", false},
		{`/c/a\*b`, "/c/a*b/x", true},
		{"wt", "/c/wt/x", true},
		{"w?", "/c/wt/x", true},
		{"wt", "/c/wt2/x", false},
	} {
		if got := (core.ScanRules{Exclude: []string{c.pat}}).Excluded(c.dir); got != c.want {
			t.Errorf("%q on %q: %v", c.pat, c.dir, got)
		}
	}
}

// The merged list is made once at its full size: growing it copied every task several times over.
func TestDiscoveryMergeAllocatesTheListOnce(t *testing.T) {
	if s := core.MergeProjects(mergeReads(50, 21)); len(s.Issues) != 1050 || cap(s.Issues) > 1060 {
		t.Errorf("%d issues in a list of %d", len(s.Issues), cap(s.Issues))
	}
	if s := core.MergeProjects(mergeReads(2, 0)); s.Issues != nil {
		t.Error("no issues must stay nil")
	}
}
