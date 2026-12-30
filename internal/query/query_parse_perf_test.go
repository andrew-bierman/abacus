package query

import (
	"slices"
	"strings"
	"testing"
)

func TestParseAndStringLowAllocAndRoundTrip(t *testing.T) {
	samples := []string{
		"status:open priority<=1 updated>7d auth",
		`!status:closed in:tasks,board "exact phrase" label:p1-bug`,
		`title:"<special,value>" who:alice-1`,
		"invalid\xffutf8 token",
	}
	for _, s := range samples {
		q, err := Parse(s)
		if err != nil {
			t.Fatalf("Parse(%q) failed: %v", s, err)
		}
		norm := q.String()
		q2, err := Parse(norm)
		if err != nil {
			t.Fatalf("Parse(String(%q)=%q) failed: %v", s, norm, err)
		}
		if q2.String() != norm {
			t.Fatalf("round-trip mismatch for %q: got %q want %q", s, q2.String(), norm)
		}
	}

	// Verify Fields returns a defensive copy without mutating cached sortedFields.
	f1 := Fields()
	if !slices.IsSorted(f1) || len(f1) == 0 {
		t.Fatalf("Fields() not sorted/non-empty: %v", f1)
	}
	f1[0] = "MUTATED"
	f2 := Fields()
	if f2[0] == "MUTATED" {
		t.Fatal("Fields() exposed mutable backing slice")
	}

	// Low-alloc check on Parse + String for typical filter query.
	q, _ := Parse("status:open priority<=1 who:alice auth")
	if allocs := testing.AllocsPerRun(50, func() {
		_ = q.String()
	}); allocs > 3 {
		t.Fatalf("Query.String() allocated %.0f times, want <= 3", allocs)
	}
}

func TestStringQuotesOversizedHandBuiltValue(t *testing.T) {
	long := strings.Repeat("a", MaxLen+1)
	q := Query{Preds: []Pred{{Field: "status", Op: OpEq, Values: []string{long}}}}
	if got, want := q.String(), `status:"`+long+`"`; got != want {
		t.Fatalf("String() = %q, want %q", got, want)
	}
}
