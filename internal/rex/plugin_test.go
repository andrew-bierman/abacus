package rex

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The Lua plugin is checked against a real Rex by hand (rex config check, rex actions); here only what
// can break silently: the actions the README names exist, and the plugin stays an opener and a focuser.
func TestRexPluginDefinesItsActionsAndOnlyOpensAndFocuses(t *testing.T) {
	b, err := os.ReadFile("../../integrations/rex/abacus.lua")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	readme, _ := os.ReadFile("../../README.md")
	for _, a := range []string{"abacus_cockpit", "abacus_layout", "abacus_monitor", "abacus_jump"} {
		if !strings.Contains(src, `name = "`+a+`"`) || !strings.Contains(string(readme), a) {
			t.Errorf("action %s must be defined in the plugin and named in the README", a)
		}
	}
	for _, bad := range []string{"rex.exec", "block.event", `"write"`, "rex.call", "close_window", "close_layer", "set_window_label", "set_block_label", "rex.client.queue", "os.execute", "io.popen", "rex.bind", "rex.set"} {
		if strings.Contains(src, bad) {
			t.Errorf("the plugin must not use %s", bad)
		}
	}
	if !strings.Contains(string(readme), "never edits your `init.lua`") {
		t.Error("README must say the plugin is installed by hand")
	}
	// Tab names and args match what `abacus rex layout` opens.
	for _, tab := range []string{`{ "Board", "board" }`, `{ "Tasks", "tasks" }`, `{ "Leases", "leases" }`, `{ "Queues", "queues" }`, `{ "Agents", "agents" }`} {
		if !strings.Contains(src, tab) {
			t.Errorf("missing tab %s", tab)
		}
	}
	if regexp.MustCompile(`\t\t*return \{ opened = opened`).MatchString(src) {
		t.Error("an empty Lua list encodes as an object; return a count")
	}
}
