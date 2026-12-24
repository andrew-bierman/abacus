package tui

import (
	"context"
	"errors"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/lambe"
)

// The sections tag the reads and timers they produce with their session and generation; these
// tests drive each section's Update directly, without the Model's broadcast guard, so a stale
// message delivered straight to a section must be rejected there too.
func TestSectionsIgnoreStaleSessionReadsDirectly(t *testing.T) {
	const cur, old = uint64(20), uint64(19)

	board := newBoardSection(boardFake())
	board.SetTheme(asciiTheme())
	board.setSession(cur)
	board.busy = true

	var leaseRead = leasesReport(core.Lease{Resource: "ac-1", State: core.LeaseHeld})
	leases := leasesWith(&leaseRead)
	leases.setSession(cur)

	queues := newLambeSection(lambe.NewDemo(), nil)
	queues.setSession(cur)

	agents := newAgentsSection(func(context.Context) core.AgentsReport { return fixtureAgents() })
	agents.setSession(cur)

	// Each stale read targets a session this section has left. None may mutate state or return a
	// command (a stale workspace refresh or refetch).
	stale := []struct {
		name string
		sec  section
		msg  tea.Msg
	}{
		{"board", board, boardMsg{report: fixtureBoard(), session: old}},
		{"leases", leases, leasesMsg{read: leasesReport(core.Lease{Resource: "stale", State: core.LeaseFree}), session: old}},
		{"queues", queues, lambeViewMsg{err: errors.New("stale queues read"), session: old}},
		{"agents", agents, agentsMsg{report: fixtureAgents(), session: old}},
	}
	for _, c := range stale {
		if _, cmd := c.sec.Update(c.msg); cmd != nil {
			t.Fatalf("%s section accepted a stale-session read and returned a command", c.name)
		}
	}
	if board.loaded || leases.loaded || queues.loaded || agents.loaded {
		t.Fatalf("stale reads mutated section state: board=%v leases=%v queues=%v agents=%v",
			board.loaded, leases.loaded, queues.loaded, agents.loaded)
	}
	if !board.busy {
		t.Fatal("a stale board read cleared the in-flight busy flag")
	}

	// The same reads tagged with the current session are accepted.
	live := []struct {
		name string
		sec  section
		msg  tea.Msg
	}{
		{"board", board, boardMsg{report: fixtureBoard(), session: cur}},
		{"leases", leases, leasesMsg{read: leaseRead, session: cur}},
		{"queues", queues, lambeViewMsg{view: lambe.View{}, session: cur}},
		{"agents", agents, agentsMsg{report: fixtureAgents(), session: cur}},
	}
	for _, c := range live {
		c.sec.Update(c.msg)
	}
	if !board.loaded || !leases.loaded || !queues.loaded || !agents.loaded {
		t.Fatalf("current-session reads were not applied: board=%v leases=%v queues=%v agents=%v",
			board.loaded, leases.loaded, queues.loaded, agents.loaded)
	}
}

func TestSectionsIgnoreWrongSessionOrGenTicksDirectly(t *testing.T) {
	const cur, old = uint64(30), uint64(29)
	const gen = 4

	board := newBoardSection(boardFake())
	board.setSession(cur)
	board.gen = gen
	board.active = true
	board.startupChecked = true

	leaseRead := leasesReport(core.Lease{Resource: "ac-1", State: core.LeaseHeld})
	leases := leasesWith(&leaseRead)
	leases.setSession(cur)
	leases.gen = gen

	queues := newLambeSection(lambe.NewDemo(), nil)
	queues.setSession(cur)
	queues.gen = gen

	agents := newAgentsSection(func(context.Context) core.AgentsReport { return fixtureAgents() })
	agents.setSession(cur)
	agents.gen = gen
	agents.active = true

	cases := []struct {
		name       string
		sec        section
		oldSession tea.Msg
		oldGen     tea.Msg
		valid      tea.Msg
	}{
		{"board", board,
			boardTickMsg{gen: gen, session: old},
			boardTickMsg{gen: gen - 1, session: cur},
			boardTickMsg{gen: gen, session: cur}},
		{"leases", leases,
			leasesTickMsg{gen: gen, session: old},
			leasesTickMsg{gen: gen - 1, session: cur},
			leasesTickMsg{gen: gen, session: cur}},
		{"queues", queues,
			lambeTickMsg{gen: gen, session: old},
			lambeTickMsg{gen: gen - 1, session: cur},
			lambeTickMsg{gen: gen, session: cur}},
		{"agents", agents,
			agentsTickMsg{gen: gen, session: old},
			agentsTickMsg{gen: gen - 1, session: cur},
			agentsTickMsg{gen: gen, session: cur}},
	}
	for _, c := range cases {
		if _, cmd := c.sec.Update(c.oldSession); cmd != nil {
			t.Fatalf("%s section accepted an old-session tick and re-armed/fetched", c.name)
		}
		if _, cmd := c.sec.Update(c.oldGen); cmd != nil {
			t.Fatalf("%s section accepted a stale-generation tick and re-armed/fetched", c.name)
		}
		if _, cmd := c.sec.Update(c.valid); cmd == nil {
			t.Fatalf("%s section rejected a current-session/current-generation tick", c.name)
		}
	}
}
