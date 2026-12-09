package query

import "testing"

func FuzzParse(f *testing.F) {
	seeds := []string{
		"",
		"   \t ",
		"lease",
		"Lease Renewal",
		`"lease renewal"`,
		"status:open",
		"status:open,blocked",
		"!status:closed",
		"-status:open",
		"assignee:ada",
		"priority:<=1",
		"priority<2",
		"created:>7d",
		"updated>7d",
		"created<2026-11-01",
		"expires>2h",
		`title:"foo bar"`,
		`title:"unterminated`,
		`"open quote`,
		`""`,
		"foo:bar",
		"blocked:maybe",
		"created<2026-13-45",
		"updated>1x",
		"in:unknown",
		"has:unknown",
		"is>blocked",
		"status:",
		"status:open,,blocked",
		"!word",
		"\x00\x01\x1f\x7f",
		"a\nb\rc\td",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		q, err := Parse(s)
		if err != nil {
			return
		}
		_ = q.String()
	})
}
