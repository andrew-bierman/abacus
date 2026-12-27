package app

import (
	"fmt"
	"slices"
	"sync"
	"testing"
)

// Each distinct warning is shown once: an earlier warning never hides a different later one.
func TestHardeningWarnOnceShowsEachDistinctWarningOnce(t *testing.T) {
	var got []string
	warn := warnOnce(func(s string) { got = append(got, s) })
	for _, s := range []string{"a", "b", "a"} {
		warn(s)
	}
	if !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("warnings = %q, want [a b]", got)
	}
}

func TestHardeningWarnOnceIsSafeForConcurrentUse(t *testing.T) {
	seen := map[string]int{} // guarded by warnOnce's own lock: the race detector fails this if it is not
	warn := warnOnce(func(s string) { seen[s]++ })
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 50 {
				warn(fmt.Sprintf("w%d", (g+i)%5))
			}
		}()
	}
	wg.Wait()
	if len(seen) != 5 {
		t.Errorf("distinct warnings = %d, want 5", len(seen))
	}
	for s, n := range seen {
		if n != 1 {
			t.Errorf("%s shown %d times", s, n)
		}
	}
}
