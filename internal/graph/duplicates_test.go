package graph

import (
	"context"
	"testing"
)

// A repeated id keeps its last record, and so only that record's dependencies.
func TestSupersededDuplicateRecordsKeepNoEdges(t *testing.T) {
	is := []Issue{
		{ID: "a", Status: StatusOpen, DependsOn: []Dependency{{ID: "b", Type: DepBlocks}}},
		{ID: "b", Status: StatusOpen},
		{ID: "a", Status: StatusOpen},
	}
	r, err := (Engine{}).Analyze(context.Background(), is)
	if err != nil {
		t.Fatal(err)
	}
	if r.TotalBlocked != 0 || r.GraphEdges != 0 {
		t.Fatalf("blocked %d edges %d, want 0 and 0", r.TotalBlocked, r.GraphEdges)
	}
}
