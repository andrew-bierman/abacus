package core_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The progress callback is told how many are done. Two workers finishing together must not reach it out of
// order: a bar that ends on 199 of 200 (or steps back) after the last read is a wrong answer.
func TestReadProjectsCachedProgressNeverStepsBack(t *testing.T) {
	ps := &scalePS{n: 40}
	ps.fps.Store("a")
	d := ps.DiscoverProjects(nil, nil)
	var mu sync.Mutex
	var seen []int
	core.ReadProjectsCached(context.Background(), d.Projects, ps.SourceFor, nil, func(done, total int) {
		if done == 1 {
			time.Sleep(60 * time.Millisecond) // the first to finish is slow to report; the others are not
		}
		mu.Lock()
		seen = append(seen, done)
		mu.Unlock()
	})
	if len(seen) != 40 {
		t.Fatalf("%d progress calls, want 40: %v", len(seen), seen)
	}
	for i := 1; i < len(seen); i++ {
		if seen[i] <= seen[i-1] {
			t.Fatalf("progress went %d then %d: %v", seen[i-1], seen[i], seen)
		}
	}
	if seen[len(seen)-1] != 40 {
		t.Fatalf("progress ended at %d of 40", seen[len(seen)-1])
	}
}
