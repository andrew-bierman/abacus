package core_test

import (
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
