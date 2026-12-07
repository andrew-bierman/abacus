package core

import (
	"path/filepath"
	"testing"
)

func TestWithViaStampsAndKeepsTheLogReadable(t *testing.T) {
	a := WithVia(FileAudit(filepath.Join(t.TempDir(), "audit.jsonl")), ViaMac)
	if err := a.Record(AuditEntry{Domain: "tasks", Verb: "create", Phase: "ok"}); err != nil {
		t.Fatal(err)
	}
	if err := a.Record(AuditEntry{Domain: "tasks", Verb: "close", Phase: "ok", Via: ViaCLI}); err != nil {
		t.Fatal(err)
	}
	r, ok := a.(AuditReader)
	if !ok {
		t.Fatal("a stamped file audit must stay readable")
	}
	es, err := r.Entries()
	if err != nil || len(es) != 2 || es[0].Via != "mac" || es[1].Via != "cli" {
		t.Fatalf("%+v %v", es, err)
	}
	if _, ok := WithVia(failAudit{}, ViaTUI).(AuditReader); ok {
		t.Fatal("a write-only audit must not claim to be readable")
	}
}
