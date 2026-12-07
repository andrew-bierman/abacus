package core_test

import (
	"flag"
	"os"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

var updateConfigDoc = flag.Bool("update-config-doc", false, "rewrite the settings table in docs/config.md")

const (
	docBegin = "<!-- settings-table:begin (generated: go test ./internal/core -run TestConfigDoc -update-config-doc) -->\n"
	docEnd   = "<!-- settings-table:end -->"
)

// docs/config.md carries the table made from the settings registry, so the doc cannot drift from the code.
func TestConfigDocTableMatchesTheSchema(t *testing.T) {
	const path = "../../docs/config.md"
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	i, j := strings.Index(doc, docBegin), strings.Index(doc, docEnd)
	if i < 0 || j < i {
		t.Fatalf("%s lacks the settings-table markers", path)
	}
	want := doc[:i+len(docBegin)] + core.ConfigDocTable() + doc[j:]
	if *updateConfigDoc {
		if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if doc != want {
		t.Errorf("the settings table in docs/config.md is out of date: go test ./internal/core -run TestConfigDoc -update-config-doc")
	}
}
