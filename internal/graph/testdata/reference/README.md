# reference documents (recorded, static)

Output of an earlier graph-insights tool (`--robot-triage|--robot-plan|--robot-insights|--robot-graph`,
version 0.27.0), recorded once on a hand-written, isolated temp project of seven invented issues
`fx-1`..`fx-7`: one dependency chain fx-1 <- fx-2 <- fx-3 and one cycle fx-5 <-> fx-6. Nothing was
run against a real project or hub, and that tool is not part of abacus.

- `triage.json`, `plan.json`, `insights.json`, `graph.json`: the cyclic project.
- `insights_acyclic.json`: the same project without the cycle (so the critical path is filled).

`parity_test.go` reads these files and compares the facts in them with what the engine computes
for the same invented issues (`fx_cyclic.jsonl`, `fx_acyclic.jsonl`). They are expected values, not
a dependency.
