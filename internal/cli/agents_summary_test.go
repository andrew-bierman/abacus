package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// A filter must not leave the report's summary describing the unfiltered fleet: "6 agents" above no rows is
// a lie, and the JSON summary is what a client prints as its headline.
func TestAgentsSummaryDescribesTheFilteredRows(t *testing.T) {
	_, out, _ := runAgentsCmd(t, "--harness", "no-such-harness", "--json")
	var r struct {
		Summary string
		Agents  []json.RawMessage
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(r.Agents) != 0 || !strings.HasPrefix(r.Summary, "0 agents") {
		t.Fatalf("summary %q above %d rows", r.Summary, len(r.Agents))
	}
	if !strings.Contains(r.Summary, "of 6") {
		t.Fatalf("the summary should say how many the filter hid: %q", r.Summary)
	}
	_, plain, _ := runAgentsCmd(t, "--state", "running")
	if !strings.Contains(plain, "1 agents: 1 running, 0 waiting, 0 idle (of 6)") {
		t.Fatalf("plain header is stale:\n%s", plain)
	}
	_, all, _ := runAgentsCmd(t)
	if !strings.Contains(all, "6 agents: 1 running, 1 waiting, 1 idle") || strings.Contains(all, "(of 6)") {
		t.Fatalf("an unfiltered report keeps its summary:\n%s", all)
	}
}
