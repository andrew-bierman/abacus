package core_test

import (
	"context"
	"errors"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The registry keeps what the app learned about an unreadable config and target sources, and a
// plain NewRegistry stays readable with no metadata.
func TestRegistryMetaCarriesConfigErrorAndTargetSources(t *testing.T) {
	plain := core.NewRegistry()
	if plain.ConfigError() != nil || plain.ConfigUnreadable() || plain.TrackerSource() != "" || plain.BoardSource() != "" {
		t.Fatalf("plain registry must have zero metadata: %+v", plain.Meta())
	}
	if plain.TrackerTargetExplicit() || plain.BoardTargetExplicit() {
		t.Fatal("plain registry must not report explicit targets")
	}

	cfgErr := errors.New("config /x/config.json is not valid JSON")
	for _, tc := range []struct {
		name                 string
		meta                 core.RegistryMeta
		trackerExp, boardExp bool
	}{
		{"config-derived", core.RegistryMeta{ConfigErr: cfgErr, TrackerSource: "config", BoardSource: "board_url (config)"}, false, false},
		{"here and default", core.RegistryMeta{ConfigErr: cfgErr, TrackerSource: "here", BoardSource: "default"}, false, false},
		{"tracker flag", core.RegistryMeta{ConfigErr: cfgErr, TrackerSource: "flag", BoardSource: "default"}, true, false},
		{"tracker env", core.RegistryMeta{ConfigErr: cfgErr, TrackerSource: "env", BoardSource: "ABACUS_BOARD_URL"}, true, true},
		{"shell board env", core.RegistryMeta{ConfigErr: cfgErr, TrackerSource: "none", BoardSource: "BOARD_URL"}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := core.NewRegistryWithMeta(tc.meta)
			if !errors.Is(reg.ConfigError(), cfgErr) || !reg.ConfigUnreadable() {
				t.Fatalf("config error not preserved: %v", reg.ConfigError())
			}
			if reg.TrackerSource() != tc.meta.TrackerSource || reg.BoardSource() != tc.meta.BoardSource {
				t.Errorf("sources = %q/%q, want %q/%q", reg.TrackerSource(), reg.BoardSource(), tc.meta.TrackerSource, tc.meta.BoardSource)
			}
			if reg.TrackerTargetExplicit() != tc.trackerExp || reg.BoardTargetExplicit() != tc.boardExp {
				t.Errorf("explicit = %v/%v, want %v/%v", reg.TrackerTargetExplicit(), reg.BoardTargetExplicit(), tc.trackerExp, tc.boardExp)
			}
		})
	}
}

type stubMod struct{ id string }

func (s stubMod) ID() string                            { return s.id }
func (s stubMod) Name() string                          { return s.id }
func (s stubMod) Detect(context.Context) core.Detection { return core.Detection{State: core.Ready} }
func (s stubMod) Doctor(context.Context) []core.Check   { return nil }
func (s stubMod) Status(context.Context) core.Status    { return core.Status{} }

type stubBoardMod struct{ stubMod }

func (stubBoardMod) Board(context.Context) (core.BoardReport, error) { return core.BoardReport{}, nil }

type stubLeaseMod struct{ stubMod }

func (stubLeaseMod) Leases(context.Context) (core.LeasesReport, error) {
	return core.LeasesReport{}, nil
}

type stubWorkspaceMod struct{ stubMod }

func (stubWorkspaceMod) Workspace(context.Context, []core.WorkspaceItem) (core.WorkspaceReport, error) {
	return core.WorkspaceReport{}, nil
}
func (stubWorkspaceMod) Open(core.Placement) core.OpenPlan { return core.OpenPlan{} }

func TestRegistryForDomainsForWorkspaceAndOnly(t *testing.T) {
	meta := core.RegistryMeta{TrackerSource: "flag", BoardSource: "BOARD_URL"}
	board := stubBoardMod{stubMod{"board"}}
	lease := stubLeaseMod{stubMod{"beads-lease"}}
	ws := stubWorkspaceMod{stubMod{"rex"}}
	reg := core.NewRegistryWithMeta(meta, board, lease, ws)

	if got := reg.ForDomains(); got != reg {
		t.Fatal("ForDomains() with no domains should return receiver unchanged")
	}
	single := reg.ForDomains(core.DomainBoard).Detect(context.Background())
	if len(single) != 1 || single[0].Module.ID() != "board" {
		t.Fatalf("ForDomains(board) = %+v", single)
	}
	multi := reg.ForDomains(core.DomainBoard, core.DomainLeases, core.DomainBoard)
	if multi.Meta() != meta {
		t.Fatalf("ForDomains lost metadata: %+v", multi.Meta())
	}
	entries := multi.Detect(context.Background())
	if len(entries) != 2 || entries[0].Module.ID() != "board" || entries[1].Module.ID() != "beads-lease" {
		t.Fatalf("ForDomains(board,leases) = %+v", entries)
	}
	wsReg := reg.ForWorkspace()
	if wsReg.Meta() != meta {
		t.Fatalf("ForWorkspace lost metadata: %+v", wsReg.Meta())
	}
	wsEntries := wsReg.Detect(context.Background())
	if len(wsEntries) != 1 || wsEntries[0].Module.ID() != "rex" {
		t.Fatalf("ForWorkspace() = %+v", wsEntries)
	}
	onlyOne := reg.Only("rex").Detect(context.Background())
	if len(onlyOne) != 1 || onlyOne[0].Module.ID() != "rex" {
		t.Fatalf("Only(rex) = %+v", onlyOne)
	}
	onlyTwo := reg.Only("board", "rex").Detect(context.Background())
	if len(onlyTwo) != 2 || onlyTwo[0].Module.ID() != "board" || onlyTwo[1].Module.ID() != "rex" {
		t.Fatalf("Only(board,rex) = %+v", onlyTwo)
	}
}
