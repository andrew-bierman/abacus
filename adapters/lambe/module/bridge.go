package lambe

import (
	"context"
	"errors"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Bridge is how `abacus tool lambe` runs lambe: with the Queues config abacus uses (LAMBE_CONFIG), or the
// chosen project's own, and the state folder setting. A project with no Queues config is refused rather
// than quietly answered from another one.
func (m *Module) Bridge(_ context.Context, s core.BridgeScope) (core.BridgeSpec, error) {
	sp := core.BridgeSpec{Bin: m.Bin(), Scrub: core.ScrubBeadsEnv}
	cfg := s.LambeConfig
	switch {
	case cfg != "":
	case s.Dir != "":
		return sp, errors.New("that project has no Queues config of its own (.lambe/config.yaml): drop --project to use the one abacus uses")
	default:
		cfg, _ = m.checkedConfig() // the service's own config when it has one, so `service install --force` keeps it
	}
	if cfg != "" {
		sp.Env = append(sp.Env, "LAMBE_CONFIG="+cfg)
	}
	if m.o.StateDir != "" {
		sp.Env = append(sp.Env, "LAMBE_STATE_DIR="+m.o.StateDir)
	}
	return sp, nil
}
