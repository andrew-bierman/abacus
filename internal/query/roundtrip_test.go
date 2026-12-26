package query

import (
	"slices"
	"testing"
)

// sameQuery is equality of what a query means: the column of a predicate is where it was typed.
func sameQuery(a, b Query) bool {
	return slices.Equal(a.Words, b.Words) && slices.EqualFunc(a.Preds, b.Preds, func(x, y Pred) bool {
		return x.Field == y.Field && x.Neg == y.Neg && x.Op == y.Op && slices.Equal(x.Values, y.Values)
	})
}

// Parse(q.String()) is q, also for a value that only means what it says inside quotes, and for text that
// carries quotes of its own.
func TestStringParsesBackToTheSameQuery(t *testing.T) {
	for _, in := range []string{
		`title:"<5"`, `!title:">=2 items"`, `status:"<open"`, `title:"a,b"`, `title:a,"<5"`,
		`foo"bar baz"`, `title:foo"a b"`, `title:"x"y"z"`, `title:"a "b" c"`, `"a"b"c"`, `title:"a,b","c,d"`,
	} {
		q, err := Parse(in)
		if err != nil {
			t.Fatalf("Parse(%q): %v", in, err)
		}
		back, err := Parse(q.String())
		if err != nil || !sameQuery(q, back) {
			t.Errorf("Parse(%q) is %+v; its text %q parses to %+v, %v", in, q, q.String(), back, err)
		}
	}
}
