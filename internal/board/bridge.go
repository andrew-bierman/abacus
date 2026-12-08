package board

import (
	"context"
	"errors"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Bridge is how `abacus tool board` runs the Board CLI: the board abacus uses (--url) and the same
// allowlisted environment as every Board read, so a token reaches only an https or local board.
func (m *Module) Bridge(ctx context.Context, s core.BridgeScope) (core.BridgeSpec, error) {
	if s.Dir != "" {
		return core.BridgeSpec{}, errors.New("a board is chosen by the board_url setting, not by project: --project and --tracker do not apply")
	}
	if m.o.URLErr != "" {
		return core.BridgeSpec{}, errors.New(m.o.URLErr)
	}
	if err := m.ensure(ctx); err != nil {
		return core.BridgeSpec{}, err
	}
	sp := core.BridgeSpec{Bin: m.Bin(), Scrub: core.ScrubBoardEnvFor(m.o.URL)}
	if m.o.URL != "" {
		sp.Pre = []string{"--url", m.o.URL}
	}
	return sp, nil
}
