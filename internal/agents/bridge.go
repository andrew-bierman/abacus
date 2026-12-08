package agents

import (
	"context"
	"errors"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Bridge is how `abacus tool abtop` runs the live monitor. It watches the whole machine, so there is no
// project to aim it at.
func (m *Monitor) Bridge(_ context.Context, s core.BridgeScope) (core.BridgeSpec, error) {
	if s.Dir != "" {
		return core.BridgeSpec{}, errors.New("the monitor watches the whole machine: --project and --tracker do not apply")
	}
	return core.BridgeSpec{Bin: m.Bin()}, nil
}
