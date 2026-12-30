package core

import (
	"math/rand"
	"testing"
)

// The compiled rules are an optimisation only: they must answer exactly what the rule-by-rule walk answers.
func TestCompiledScanRulesAgreeWithWalk(t *testing.T) {
	dirs := []string{
		"/", "/a", "/a/b", "/a/b/c", "/a/bc", "/a/b/c/d/e", "/home/u/Code/old-1", "/home/u/Code/old-1/x/y",
		"/home/u/Code/old-10", "/home/u/Code/_hidden/proj", "/tmp/node_modules/pkg", "/a/b/",
		"/a//b", "/a/./b", "a/b", "a", ".", "", "/a b/c*d", "/x/[y]/z",
	}
	rules := []string{
		"/", "/a", "/a/b", "/a/", "/a/b/", "/a/*", "/a/*/c", "/*", "/a/?", "/a/b*", "/*/b/*", "/home/u/Code/old-1",
		"/home/u/Code/old-*", "/home/u/Code/old-1/*", "/home/u/Code/_*", "/x/[y]/z", `/x/\[y\]/z`, "/a/[bc]/*",
		"node_modules", "_*", "old-?", "b", "c*", "[ab]", "a b", "nope", "/nope/*/deep",
	}
	r := rand.New(rand.NewSource(1))
	pick := func() []string {
		var out []string
		for range r.Intn(6) {
			out = append(out, rules[r.Intn(len(rules))])
		}
		return out
	}
	check := func(ex, in []string) {
		t.Helper()
		sr := ScanRules{Exclude: ex, Include: in}
		c := sr.Compile()
		for _, d := range dirs {
			want := anyRule(ex, d) && !anyRule(in, d)
			if got := c.Excluded(d); got != want || sr.Excluded(d) != want {
				t.Fatalf("dir %q exclude %q include %q: compiled %v, walk %v", d, ex, in, got, want)
			}
		}
	}
	for _, rule := range rules { // every rule alone, and as an include override
		check([]string{rule}, nil)
		check([]string{"/"}, []string{rule})
	}
	for range 5000 {
		check(pick(), pick())
	}
	if (ScanRules{}).Compile().Excluded("/a") {
		t.Fatal("no rules exclude nothing")
	}
}
