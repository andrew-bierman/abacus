package trackerstore

import "github.com/andrew-bierman/taskstore"

func mustCreateInput() taskstore.CreateInput {
	return taskstore.CreateInput{Title: "round trip", Priority: intPtr(1)}
}

func intPtr(v int) *int { return &v }
