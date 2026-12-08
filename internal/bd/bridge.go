package bd

import (
	"context"
	"fmt"
	"strings"

	"github.com/andrew-bierman/abacus/internal/core"
)

// maxNamed bounds how many project names a refusal lists.
const maxNamed = 12

// Bridge is how `abacus tool bd` runs bd: aimed at the chosen project with -C, else at the tracker abacus
// resolved (setting, then the working directory's own), scrubbed of inherited BEADS_*/BD_* variables so
// nothing else steers it, and under the default actor. With none chosen it never guesses between
// several projects: bd would act on whichever one a stray setting named.
func (m *Module) Bridge(_ context.Context, s core.BridgeScope) (core.BridgeSpec, error) {
	sp := core.BridgeSpec{Bin: m.Bin(), Scrub: core.ScrubBeadsEnv}
	if s.Actor != "" {
		sp.Env = []string{"BEADS_ACTOR=" + s.Actor}
	}
	dir := s.Dir
	if dir == "" {
		dir = m.TrackerDir()
	}
	switch {
	case dir != "":
		sp.Pre = []string{"-C", dir}
	case s.Unscoped || core.HasTracker(""):
	default:
		found := m.Found().Projects
		switch len(found) {
		case 0:
			return sp, errNoTracker
		case 1:
			sp.Pre = []string{"-C", found[0].Dir}
		default:
			var names []string
			for i, p := range found {
				if i == maxNamed {
					names = append(names, fmt.Sprintf("and %d more (abacus workspaces lists them)", len(found)-maxNamed))
					break
				}
				names = append(names, core.Sanitize(p.Name))
			}
			return sp, fmt.Errorf("which project? use --project NAME (one of: %s), or --tracker DIR, or run inside a project", strings.Join(names, ", "))
		}
	}
	return sp, nil
}
