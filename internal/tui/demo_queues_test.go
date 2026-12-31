package tui

import "context"

// emptyQueuesReader answers with an empty view: for tests that drive the
// section with explicit messages instead of a real read.
var emptyQueuesReader = func(context.Context) (queuesView, error) { return queuesView{}, nil }
