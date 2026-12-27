package lambe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

type initRun struct {
	exit  int
	write string // the config it leaves behind, "" for none
}

func (r initRun) Run(context.Context, string, ...string) ([]byte, int, error) {
	if r.write != "" {
		_ = os.WriteFile(r.write, []byte("x: 1\n"), 0o600)
	}
	return nil, r.exit, nil
}

// A lambe init that was killed, or failed after writing its files, may have set something up: that is an unknown
// outcome, never "nothing was set up".
func TestAPartialInitIsAnUnknownOutcome(t *testing.T) {
	for name, c := range map[string]struct {
		exit    int
		write   bool
		unknown bool
	}{
		"killed":                      {-1, false, true},
		"killed after the config":     {-1, true, true},
		"failed after the config":     {1, true, true},
		"finished without the config": {0, false, true},
		"failed with nothing written": {1, false, false},
	} {
		cfg := filepath.Join(t.TempDir(), "lambe.yaml")
		r := initRun{exit: c.exit}
		if c.write {
			r.write = cfg
		}
		m := guideModule(t, &fakeRunner{resp: map[string]result{}})
		m.o.InitRunner = func(string) core.Runner { return r }
		err := m.RunInit(context.Background(), t.TempDir(), cfg)
		if err == nil || errors.Is(err, core.ErrOutcomeUnknown) != c.unknown {
			t.Errorf("%s: %v", name, err)
		}
	}
}
