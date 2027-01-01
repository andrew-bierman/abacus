package lambe

import (
	"context"
	"fmt"
	"regexp"

	"github.com/andrew-bierman/abacus/internal/core"
)

// missingRunnerRE is how lambe's doctor says the configured agent runner is not on PATH.
var missingRunnerRE = regexp.MustCompile(`cannot find agent executable "([^"]+)"`)

// humanRunnerCheck rewrites lambe's "cannot find agent executable" failure into words a person can act on, and tells
// "not installed" from "installed, but not on the PATH this process runs with" by looking in the login shell's PATH.
// Any other check is returned unchanged. found is injected so tests never run a shell.
func humanRunnerCheck(c core.Check, found func(name string) string) core.Check {
	m := missingRunnerRE.FindStringSubmatch(c.Detail)
	if m == nil || c.Status != core.StatusFail {
		return c
	}
	name := m[1]
	const setting = "set acp.agent (or acp.command, a full path) in the Queues settings file"
	if found(name) != "" {
		c.Detail = fmt.Sprintf("Your agent runner %q is installed, but it is not on the PATH Abacus runs with.", name)
		c.Fix = "start Abacus from a terminal, or " + setting
		return c
	}
	c.Detail = fmt.Sprintf("Your agent runner %q was not found. Install it or choose another.", name)
	c.Fix = "install " + name + ", or " + setting
	return c
}

// otherConfigRE is lambe's warning that the installed background service was written for another config file.
var otherConfigRE = regexp.MustCompile(`, but its unit points at a different config than .*$`)

// unitRunsRE is the same warning in newer lambe: it names both files.
var unitRunsRE = regexp.MustCompile(`, but the unit runs .* and this check used .*$`)

// humanServiceCheck says that warning without file paths. Abacus checks the config the service runs, so this shows only
// when the unit could not be read; the fix keeps lambe's two choices (check the unit's config, or reinstall).
func humanServiceCheck(c core.Check) core.Check {
	if c.Status == core.StatusWarn && (otherConfigRE.MatchString(c.Detail) || unitRunsRE.MatchString(c.Detail)) {
		c.Detail = unitRunsRE.ReplaceAllString(otherConfigRE.ReplaceAllString(c.Detail, ", but it runs a different Queues config than the one checked"), ", but it runs a different Queues config than the one checked")
	}
	return c
}

// humanChecks makes lambe's doctor checks read as product text.
func humanChecks(ctx context.Context, checks []core.Check) []core.Check {
	for i := range checks {
		checks[i] = humanServiceCheck(humanRunnerCheck(checks[i], func(n string) string { return core.FindOnLoginPath(ctx, n) }))
	}
	return checks
}
