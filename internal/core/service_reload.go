package core

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// ServiceReloadSummary is what reloading the background service does, in the words a confirmation shows. It is never
// run on its own: a person confirms it (the Mac app and the cockpit each ask first).
const ServiceReloadSummary = "Reinstalls the Queues background service: it rewrites the unit that launchd (or systemd) uses to keep the Queues supervisor running, keeping the Queues config the service already runs (Abacus's own when there is none) and refreshing its PATH, and restarts it. Runs that are in progress keep going; the supervisor restarts."

// ServiceReloadOffered says whether Diagnostics should offer "Reload background service": the Queues service check
// warns, and its fix is to reinstall the unit.
func ServiceReloadOffered(mods []ModuleReport) bool {
	for _, m := range mods {
		if m.ID != "lambe" {
			continue
		}
		for _, c := range m.Checks {
			if c.Name == "background service" && c.Status.Normalize() != StatusOK && strings.Contains(c.Fix, "service install --force") && !strings.Contains(c.Fix, "--config") { // a config choice is the person's, not this button's
				return true
			}
		}
	}
	return false
}

// ReloadQueuesService runs `lambe service install --force` through the tool bridge (so it gets the config and state
// folder Abacus uses and the login PATH) and returns the tool's own last line. The caller must have asked a person.
func ReloadQueuesService(ctx context.Context, entries []Entry) (string, error) {
	var en *Entry
	for i := range entries {
		if entries[i].Module.ID() == "lambe" {
			en = &entries[i]
		}
	}
	if en == nil || en.Detection.State != Ready {
		return "", fmt.Errorf("Queues is not available")
	}
	br, ok := en.Module.(Bridger)
	if !ok {
		return "", fmt.Errorf("Queues cannot be run through abacus")
	}
	spec, err := br.Bridge(ctx, BridgeScope{})
	if err != nil {
		return "", err
	}
	if spec.Bin == "" {
		return "", fmt.Errorf("Queues is not available")
	}
	if err := CheckInstalled(spec.Bin); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, spec.Bin, append(append([]string{}, spec.Pre...), "service", "install", "--force")...)
	if err := setProcessGroup(cmd); err != nil {
		return "", err
	}
	cmd.Env = ToolEnv(spec.Scrub, spec.Env)
	out, err := cmd.CombinedOutput()
	last := lastLine(Sanitize(string(out)))
	if err != nil {
		return "", fmt.Errorf("%s", strings.TrimSpace(last+" ("+Sanitize(err.Error())+")"))
	}
	return last, nil
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
