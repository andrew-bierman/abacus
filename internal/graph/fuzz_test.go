package graph

import (
	"bytes"
	"testing"
)

func FuzzParseIssues(f *testing.F) {
	seeds := [][]byte{
		// Empty and whitespace-only streams.
		[]byte(""),
		[]byte("   \n\t\r\n  "),

		// Valid JSONL issue lines with string-form and object-form dependencies, blocks, labels, and timestamps.
		[]byte("{\"id\":\"a\",\"title\":\"First\",\"status\":\"open\",\"priority\":1,\"issue_type\":\"task\",\"updated_at\":\"2026-12-09T08:00:00Z\",\"dependencies\":[\"b\",{\"depends_on_id\":\"c\",\"type\":\"blocks\"}],\"blocks\":[\"d\"],\"labels\":[\"p1\"]}\n{\"id\":\"b\",\"title\":\"Second\",\"status\":\"in_progress\"}\n"),

		// JSON array export with mixed dependency spellings and duplicate IDs.
		[]byte(`[{"id":"a","title":"A","status":"OPEN ","blocks":["b"]},{"id":"b","title":"B","status":"tombstone","dependencies":["a",{"id":"c","dependency_type":"related"},{"depends_on_id":"d"},{}]},{"id":"a","title":"A2","status":"closed"}]`),

		// Mixed valid/invalid lines and _type filtering.
		[]byte("{\"id\":\"ok-1\",\"title\":\"Valid\"}\n{\"_type\":\"event\",\"id\":\"ev-1\"}\n{not-json}\n{\"title\":\"missing-id\"}\n"),

		// Missing fields and empty objects.
		[]byte("{}\n[]\n[null,{}]\n"),

		// Truncated JSON (array and JSONL).
		[]byte(`[{"id":"a","dependencies":["b"`),
		[]byte("{\"id\":\"a\",\"title\":\"truncated"),
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		issues, err := ParseIssues(bytes.NewReader(data))
		if err != nil {
			return
		}
		_ = Edges(issues)
	})
}
