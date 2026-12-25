package cli

import (
	"bytes"
	"os"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The audit behind the demo guard: in demo mode no record can be written, so the gate refuses to run.
func TestDemoAuditBackstopBlocksTheGate(t *testing.T) {
	if err := auditFor(Deps{Out: &counter{demo: true}}).Record(core.AuditEntry{}); err == nil {
		t.Error("a demo run could record an audit entry")
	}
	if err := auditFor(Deps{Out: &counter{}, Audit: demoAudit{}}).Record(core.AuditEntry{}); err == nil {
		t.Error("an explicit audit is still used outside demo mode")
	}
}

// A terminal check looks through abacus's own wrappers: stdout sent to a pipe or a file is not a terminal,
// while a plain writer (as tests pass) is still taken at its word.
func TestInteractiveLooksUnderTheOutputWrappers(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if interactive(rawWriter(&counter{w: w})) || interactive(rawWriter(&sink{w: w})) {
		t.Error("a wrapped pipe was taken for a terminal")
	}
	if !interactive(rawWriter(&counter{w: &bytes.Buffer{}})) {
		t.Error("a wrapped plain writer is taken at its word")
	}
}
