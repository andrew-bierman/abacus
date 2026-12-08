package core

import (
	"slices"
)

// Demo setup: the first-run steps of invented data, so a client can show its setup sheets with no tracker.
// Nothing here reads or plans against anything real, and nothing built from it can be applied (demo data
// cannot be changed): every step is planned as a demo plan, marked with a DemoDigest.

type demoStep struct {
	info StepInfo
	argv []string
}

// demoSetup is the first-run steps as they stand with several projects found and no tracker selected:
// the projects are shown together (nothing to pick), the lease actor has a default (nothing to choose), and
// Queues is the one step that can still be applied.
func demoSetup() []demoStep {
	qArgv := []string{"lambe", "init", "--config", "/path/to/lambe.yaml"}
	return []demoStep{
		{StepInfo{Step: StepWorkspace, Domain: DomainTasks, State: StepDone, Message: "3 projects found, showing all"}, nil},
		{StepInfo{Step: StepQueues, Domain: DomainQueues, State: StepNeeded, Message: "Queues need a supervisor config",
			Lines: []string{"write a starter supervisor config", "config: /path/to/lambe.yaml", "workspace files: a starter WORKFLOW.md and formula in /path/to/project",
				"nothing is started: you run the supervisor yourself (lambe run)"}, Command: DisplayArgv(qArgv)}, qArgv},
		{StepInfo{Step: StepActor, Domain: DomainLeases, State: StepDone, Message: "Leases is set up"}, nil},
	}
}

// DemoSetupSteps is `setup` of demo data: what Setup.Steps would report.
func DemoSetupSteps() []StepInfo {
	var out []StepInfo
	for _, d := range demoSetup() {
		out = append(out, d.info)
	}
	return out
}

// DemoSetupStepPlans is DemoSetupSteps as reviewed, for SetupDigest (wrap it in DemoDigest).
func DemoSetupStepPlans() []SetupStepPlan {
	var out []SetupStepPlan
	for _, d := range demoSetup() {
		sp := SetupStepPlan{Step: d.info.Step, State: d.info.State, Message: d.info.Message}
		if d.info.State == StepNeeded {
			sp.Argv = d.argv
		}
		out = append(out, sp)
	}
	return out
}

// DemoSetupPlan is the plan of one demo step and its digest (not yet demo-marked: wrap it in DemoDigest, as
// every demo digest is); false when the step has nothing to do now (not offered, as for a real one).
func DemoSetupPlan(step StepID) (lines, argv []string, digest string, ok bool) {
	for _, d := range demoSetup() {
		if d.info.Step == step && d.info.State == StepNeeded {
			return slices.Clone(d.info.Lines), slices.Clone(d.argv), PlanDigest("setup", string(step), []string{""}, [][]string{d.argv}, nil), true
		}
	}
	return nil, nil, "", false
}
