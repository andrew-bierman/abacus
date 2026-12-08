package core

import "strings"

// Onboarding is the one "first run" signal Doctor shares with the welcome screens: Tasks has no tracker
// to read yet (the same condition as the TUI and Mac welcome, where the workspace step is not done) and
// nothing about the install itself is wrong. While it holds, a check that only says "this part is not
// set up yet" is reported as a neutral skip with the next step, never as a warning or failure, so a
// fresh install does not read as broken. A real fault (a broken or unusable tool, an unreadable or
// invalid config file, duplicate installs) is not affected and still warns or fails.

// OnboardingHint is the next step shown beside a check that is only waiting for setup.
const OnboardingHint = "finish setup: run abacus setup"

// notSetUp is whether a module's check only reports that its part of first-run setup is missing.
func notSetUp(moduleID string, c Check) bool {
	if c.Status != StatusFail && c.Status != StatusWarn {
		return false
	}
	d := strings.ToLower(c.Detail)
	switch moduleID + "/" + c.Name {
	case "lambe/config", "lambe/configuration": // a missing file, not an unreadable or invalid one
		return strings.HasPrefix(d, "no config at")
	case "beads-lease/actor":
		return strings.Contains(d, "is not set")
	case "beads-lease/coord", "beads-lease/hub wrapper":
		return strings.Contains(d, "not found")
	case "bd/tracker":
		return true // bd only warns here when no tracker is selected
	case "board/board":
		return strings.Contains(c.Detail, BoardNotSetUpReason)
	}
	return false
}

// softenForOnboarding turns the not-set-up checks into neutral skips, in place.
func softenForOnboarding(mods []ModuleReport) {
	for i := range mods {
		for j, c := range mods[i].Checks {
			if notSetUp(mods[i].ID, c) {
				mods[i].Checks[j] = Check{Name: c.Name, Status: StatusSkip, Detail: "not set up yet", Fix: OnboardingHint}
			}
		}
	}
}
