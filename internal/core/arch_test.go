package core_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The lambe adapter is an out-of-process program: no package under
// internal/ (core, CLI, TUI, app, serve) may import it, and it imports no
// internal/ package itself. The contract is the only meeting point.
func TestAdapterIsOutOfProcess(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, dir := range []string{"internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			fset := token.NewFileSet()
			f, perr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if perr != nil {
				return perr
			}
			for _, imp := range f.Imports {
				if strings.Contains(imp.Path.Value, "/adapters/lambe") {
					t.Errorf("%s imports the adapter; adapters are programs, not packages", path)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// The adapter itself: stdlib only.
	err := filepath.WalkDir(filepath.Join(root, "adapters", "lambe"), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || filepath.Base(path) == "main.go" {
			return err
		}
		fset := token.NewFileSet()
		f, perr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if perr != nil {
			return perr
		}
		for _, imp := range f.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			if strings.HasPrefix(p, "github.com/andrew-bierman/abacus/") {
				t.Errorf("%s imports %s; the adapter uses only the public contract", path, p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
