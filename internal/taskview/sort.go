package taskview

import (
	"sort"
	"strings"
	"time"
)

// SortKey is one of the eight orderings (the same set b9s offers).
type SortKey string

const (
	SortPriority SortKey = "priority"
	SortCreated  SortKey = "created"
	SortUpdated  SortKey = "updated"
	SortTitle    SortKey = "title"
	SortStatus   SortKey = "status"
	SortType     SortKey = "type"
	SortDeps     SortKey = "deps"
	SortDeferred SortKey = "deferred"
)

// SortKeys is the cycle order of the sort key.
var SortKeys = []SortKey{SortPriority, SortCreated, SortUpdated, SortTitle, SortStatus, SortType, SortDeps, SortDeferred}

// Sort is a key and a direction. Ties are always broken by id, ascending, whatever the direction,
// so the order is total and a refresh never shuffles equal rows.
type Sort struct {
	Key  SortKey
	Desc bool
}

// DefaultSort is priority, most urgent first.
func DefaultSort() Sort { return Sort{Key: SortPriority} }

// DefaultDesc is the natural direction of a key: newest first for times, most dependencies first
// for deps, and A to Z or P0 first for the rest.
func (k SortKey) DefaultDesc() bool {
	return k == SortCreated || k == SortUpdated || k == SortDeps
}

// Valid reports whether k is one of the eight keys.
func (k SortKey) Valid() bool {
	for _, s := range SortKeys {
		if s == k {
			return true
		}
	}
	return false
}

// Next is the following key in its natural direction.
func (s Sort) Next() Sort {
	for i, k := range SortKeys {
		if k == s.Key {
			n := SortKeys[(i+1)%len(SortKeys)]
			return Sort{Key: n, Desc: n.DefaultDesc()}
		}
	}
	return DefaultSort()
}

// Flip reverses the direction.
func (s Sort) Flip() Sort { return Sort{Key: s.Key, Desc: !s.Desc} }

// statusRank orders the known statuses by how far along they are; an unknown status goes last.
func statusRank(s string) int {
	for i, k := range []string{"open", "in_progress", "blocked", "deferred", "closed"} {
		if s == k {
			return i
		}
	}
	return 5
}

// cmp compares two rows on the key alone: -1, 0 or +1 in ascending order, and whether the
// value is missing on either side (a missing value sorts last in both directions).
func cmpKey(k SortKey, a, b row) (c int, missing bool) {
	switch k {
	case SortPriority:
		return cmpInt(a.Priority, b.Priority), false
	case SortCreated:
		return cmpTime(a.created, b.created)
	case SortUpdated:
		return cmpTime(a.updated, b.updated)
	case SortDeferred:
		return cmpTime(a.deferUntil, b.deferUntil)
	case SortTitle:
		return cmpText(a.Title, b.Title)
	case SortStatus:
		if c := cmpInt(statusRank(a.Status), statusRank(b.Status)); c != 0 {
			return c, false
		}
		return strings.Compare(a.Status, b.Status), false
	case SortType:
		return cmpText(a.Type, b.Type)
	case SortDeps:
		if c := cmpInt(a.BlockedBy, b.BlockedBy); c != 0 {
			return c, false
		}
		return cmpInt(a.Blocks, b.Blocks), false
	}
	return 0, false
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func cmpTime(a, b time.Time) (int, bool) {
	switch {
	case a.IsZero() && b.IsZero():
		return 0, true
	case a.IsZero():
		return 1, true
	case b.IsZero():
		return -1, true
	case a.Before(b):
		return -1, false
	case a.After(b):
		return 1, false
	}
	return 0, false
}

// less is the whole comparator: the key in the chosen direction, a missing value last, then id.
func less(s Sort, a, b row) bool {
	c, missing := cmpKey(s.Key, a, b)
	if c != 0 {
		if s.Desc && !missing {
			c = -c
		}
		return c < 0
	}
	if c := natural(a.ID, b.ID); c != 0 {
		return c < 0
	}
	return a.ID < b.ID
}

// cmpText compares text without regard to case, with runs of digits as numbers ("task 2" before "task 10"); an
// empty value is missing and sorts last in both directions.
func cmpText(a, b string) (int, bool) {
	switch {
	case a == "" && b == "":
		return 0, true
	case a == "":
		return 1, true
	case b == "":
		return -1, true
	}
	if c := natural(strings.ToLower(a), strings.ToLower(b)); c != 0 {
		return c, false
	}
	return strings.Compare(a, b), false
}

// natural is strings.Compare with each run of digits compared by value (a longer run of zeros only breaks a tie).
func natural(a, b string) int {
	for a != "" && b != "" {
		if isDigit(a[0]) && isDigit(b[0]) {
			i, j := digitRun(a), digitRun(b)
			x, y := strings.TrimLeft(a[:i], "0"), strings.TrimLeft(b[:j], "0")
			if len(x) != len(y) {
				return cmpInt(len(x), len(y))
			}
			if c := strings.Compare(x, y); c != 0 {
				return c
			}
			a, b = a[i:], b[j:]
			continue
		}
		if a[0] != b[0] {
			return cmpInt(int(a[0]), int(b[0]))
		}
		a, b = a[1:], b[1:]
	}
	return cmpInt(len(a), len(b))
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

func digitRun(s string) int {
	i := 0
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	return i
}

func sortRows(rows []row, s Sort) {
	sort.SliceStable(rows, func(i, j int) bool { return less(s, rows[i], rows[j]) })
}
