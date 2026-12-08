package beadslease

import (
	"context"
	"errors"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Bridge is how `abacus tool beads-lease` runs the lease tool: the hub is shared by every project, so
// there is no project to aim at; the call runs under the default actor.
func (m *Module) Bridge(_ context.Context, s core.BridgeScope) (core.BridgeSpec, error) {
	if s.Dir != "" {
		return core.BridgeSpec{}, errors.New("leases live on one hub shared by every project: --project and --tracker do not apply")
	}
	sp := core.BridgeSpec{Bin: m.Bin()}
	if s.Actor != "" {
		sp.Env = []string{actorEnv + "=" + s.Actor}
	}
	return sp, nil
}
