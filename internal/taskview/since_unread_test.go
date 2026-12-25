package taskview

import (
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// A tracker may hold an id no write would accept; it is not gone either while its project cannot be read.
func TestKeepUnreadKeepsEveryIDOfTheProject(t *testing.T) {
	was := view(iss("a:t-1", "open", 2), iss("b:t-1", "open", 2), iss("b:old id/7", "open", 2)).State()
	cur := view(iss("a:t-1", "open", 2))
	now, kept := cur.State().KeepUnread(was, []string{"b"})
	if _, removed := cur.Since(was, now); kept != 2 || len(removed) != 0 {
		t.Fatalf("kept %d, removed %v", kept, removed)
	}
	if _, kept := view().State().KeepUnread(was, []string{"a"}); kept != 1 {
		t.Fatalf("kept %d tasks of a", kept)
	}
}

func TestProjectOf(t *testing.T) {
	for id, want := range map[string]string{"b:t-1": "b", "a:b:t-1": "a:b", "t-1": "", "": "", core.QualifiedID("x (y)", "t 1"): "x (y)"} {
		if got := ProjectOf(id); got != want {
			t.Errorf("%q: %q, want %q", id, got, want)
		}
	}
}
