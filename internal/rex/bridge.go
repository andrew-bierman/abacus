package rex

import (
	"context"
	"errors"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Bridge is how `abacus tool rex` runs rex: with the same trimmed environment as every Rex call
// (ABACUS_REX_PASS_ENV adds names).
func (m *Module) Bridge(_ context.Context, s core.BridgeScope) (core.BridgeSpec, error) {
	if s.Dir != "" {
		return core.BridgeSpec{}, errors.New("terminal workspaces are not per project: --project and --tracker do not apply")
	}
	return core.BridgeSpec{Bin: m.Bin(), Scrub: ScrubEnvWith(m.o.PassEnv)}, nil
}
