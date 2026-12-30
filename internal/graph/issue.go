// Package graph is the in-process graph-insights engine, the only one abacus has. It owns the
// issue model abacus feeds to an analyzer, reads issues from the tracker's JSON export, and
// returns the core.InsightsReport behind core.InsightsProvider. Core imports nothing from here.
//
// The analysis itself is engine.go (definitions) over the algorithms in package engine.
package graph

import (
	"strings"
	"time"
)

// Status is an issue status as the tracker reports it, lowercased. The five statuses abacus
// knows by name have constants; any other value (a custom workflow state) is kept as is and the
// analyzer treats it as parked: neither closed nor actionable.
type Status string

const (
	StatusOpen       Status = "open"
	StatusInProgress Status = "in_progress"
	StatusBlocked    Status = "blocked"
	StatusDeferred   Status = "deferred"
	StatusClosed     Status = "closed"
)

// ParseStatus normalizes a tracker status. An empty status reads as open (the tracker's default
// for a new issue); "tombstone" (a soft-deleted issue) reads as closed.
func ParseStatus(raw string) Status {
	switch raw {
	case "", "open":
		return StatusOpen
	case "in_progress":
		return StatusInProgress
	case "blocked":
		return StatusBlocked
	case "deferred":
		return StatusDeferred
	case "closed", "tombstone":
		return StatusClosed
	}
	s := Status(strings.ToLower(strings.TrimSpace(raw)))
	switch s {
	case "":
		return StatusOpen
	case "tombstone":
		return StatusClosed
	}
	return s
}

// DepType is how one issue depends on another.
type DepType string

const (
	// DepBlocks is the one hard dependency: the depended-on issue must close first.
	DepBlocks DepType = "blocks"
	// The rest are soft or structural links the tracker records; the analyzer decides how each
	// counts (see engine.go), and an unknown type never blocks.
	DepConditionalBlocks DepType = "conditional-blocks"
	DepWaitsFor          DepType = "waits-for"
	DepParentChild       DepType = "parent-child"
	DepRelated           DepType = "related"
	DepDiscoveredFrom    DepType = "discovered-from"
)

// ParseDepType normalizes a tracker dependency type. An empty type reads as DepBlocks, which is
// the tracker's default for `bd dep add`.
func ParseDepType(raw string) DepType {
	switch raw {
	case "", "blocks":
		return DepBlocks
	case "conditional-blocks":
		return DepConditionalBlocks
	case "waits-for":
		return DepWaitsFor
	case "parent-child":
		return DepParentChild
	case "related":
		return DepRelated
	case "discovered-from":
		return DepDiscoveredFrom
	}
	t := DepType(strings.ToLower(strings.TrimSpace(raw)))
	if t == "" {
		return DepBlocks
	}
	return t
}

// Dependency says the owning issue depends on issue ID: when Type is DepBlocks, ID must be
// closed before the owner is actionable.
type Dependency struct {
	ID   string
	Type DepType
	Gate string // waits-for only: core.GateAnyChildren, or "" (all children)
}

// Issue is the part of a tracker issue the graph analysis needs. Text fields come from outside
// abacus and are sanitized where they reach a report, not here.
type Issue struct {
	ID       string
	Title    string
	Status   Status
	Priority int
	Type     string
	// UpdatedAt is when the issue last changed (zero when the source has none); the analysis
	// uses it to flag stale work.
	UpdatedAt time.Time
	// DependsOn are the issues this one depends on ("this is blocked by").
	DependsOn []Dependency
	// Blocks are the issues that depend on this one ("this blocks"). It is the inverse of
	// DependsOn, for sources that record the link on the blocker: "a blocks b" means b depends
	// on a, and the analyzer sees one and the same edge either way.
	Blocks []string
	// Labels are the issue's labels.
	Labels []string
}

// Edges returns every dependency edge in issues as (dependent, dependsOn, type), merging the
// DependsOn and Blocks spellings, dropping exact duplicates and edges that name an issue that
// is not in the set (the tracker may hold links to deleted or out-of-scope issues).
func Edges(issues []Issue) []Edge {
	total := 0
	for _, i := range issues {
		total += len(i.DependsOn) + len(i.Blocks)
	}
	if total == 0 {
		return nil
	}
	known := make(map[string]struct{}, len(issues))
	for _, i := range issues {
		known[i.ID] = struct{}{}
	}
	seen := make(map[Edge]struct{}, total)
	out := make([]Edge, 0, total)
	for _, i := range issues {
		for _, d := range i.DependsOn {
			if _, ok := known[d.ID]; !ok {
				continue
			}
			e := Edge{Dependent: i.ID, DependsOn: d.ID, Type: d.Type}
			if _, dup := seen[e]; dup {
				continue
			}
			seen[e] = struct{}{}
			out = append(out, e)
		}
		for _, b := range i.Blocks {
			if _, ok := known[b]; !ok {
				continue
			}
			e := Edge{Dependent: b, DependsOn: i.ID, Type: DepBlocks}
			if _, dup := seen[e]; dup {
				continue
			}
			seen[e] = struct{}{}
			out = append(out, e)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Edge is one dependency: Dependent cannot proceed until DependsOn is done (for DepBlocks).
type Edge struct {
	Dependent string
	DependsOn string
	Type      DepType
}
