package core_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Front-ends sit on core, never the reverse: core and the tool modules must not
// import a UI library or a front-end package, so another GUI can reuse them unchanged.
func TestLogicPackagesImportNoUI(t *testing.T) {
	banned := []string{"charmbracelet", "internal/tui"}
	for _, dir := range []string{".", "../../adapters/lambe/module", "../bd", "../beadslease", "../cli", "../demo", "../rex", "../taskview", "../query", "../serve"} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			af, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range af.Imports {
				for _, b := range banned {
					if strings.Contains(imp.Path.Value, b) {
						t.Errorf("%s imports %s", f, imp.Path.Value)
					}
				}
			}
		}
	}
}

// The front ends read lambe only through the factory.v1 adapter (or the
// registry's Queues provider): no production file in core, cli or tui may
// import adapters/lambe/module. The package itself is the registry provider
// internal/app wires in; tests may still use its demo fixtures.
func TestFrontEndsImportNoLambePackage(t *testing.T) {
	for _, dir := range []string{".", "../cli", "../tui"} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			af, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range af.Imports {
				if strings.Contains(imp.Path.Value, "adapters/lambe") {
					t.Errorf("%s imports %s; read lambe through the factory.v1 adapter", f, imp.Path.Value)
				}
			}
		}
	}
}

// The factory.v1 adapters are out-of-process programs: no package under
// internal/ may import one, except internal/app, the wiring, which imports
// the lambe module package (adapters/lambe) as the registry Queues provider.
// The adapter programs themselves import no internal/ package: the contract
// is the only meeting point.
func TestAdapterIsOutOfProcess(t *testing.T) {
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(filepath.Join(root, "internal"), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		fset := token.NewFileSet()
		f, perr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if perr != nil {
			return perr
		}
		for _, imp := range f.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			if !strings.Contains(p, "/adapters/") {
				continue
			}
			if filepath.Dir(path) == filepath.Join(root, "internal", "app") && p == "github.com/andrew-bierman/abacus/adapters/lambe/module" {
				continue
			}
			t.Errorf("%s imports %s; adapters are programs, not packages (only internal/app wires in adapters/lambe/module)", path, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Each adapter program itself: stdlib only.
	for _, adapter := range []string{"lambe", "gc", "omnigent", "ssh", "rex", "tailscale"} {
		checkAdapterStdlibOnly(t, filepath.Join(root, "adapters", adapter, "adapter"))
	}
}

func checkAdapterStdlibOnly(t *testing.T, dir string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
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
