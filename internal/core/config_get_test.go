package core_test

import (
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Every settable key can be read back, search_history reads "on" unless it is "off", and an
// unknown key is an error rather than an empty value.
func TestConfigGetReadsEveryKnownKey(t *testing.T) {
	c := core.Config{Actor: "a", TrackerDir: "/t", LambeConfig: "/l.yaml", BoardURL: "https://b.example", AgentCommand: []string{"a", "{title}"}, FactoryAdapter: []string{"/x/adapter.sh"}, Roots: []string{"/r1", "/r2"}, Home: "/h", BdPath: "/bin/bd", UI: core.UIConfig{HiddenTabs: []string{"leases"}}}
	want := map[string]string{"actor": "a", "tracker_dir": "/t", "lambe_config": "/l.yaml", "board_url": "https://b.example", "search_history": "on", "update_check": "on", "bd_path": "/bin/bd", "beads_lease_path": "", "lambe_path": "", "board_path": "", "abtop_path": "", "rex_path": "", "agent_command": `["a","{title}"]`, "factory_adapter": `["/x/adapter.sh"]`, "roots": "/r1:/r2", "exclude": "", "include": "", "home": "/h", "ui.hidden_tabs": "leases", "ui.hidden_views": "", "ui.hide_footer_hints": "", "ui.hide_doctor_details": "", "ui.columns.tasks": ""}
	if len(want) != len(core.ConfigKeys) {
		t.Fatalf("ConfigKeys has %v; update this test with the new key", core.ConfigKeys)
	}
	for _, k := range core.ConfigKeys {
		got, err := c.Get(k)
		if err != nil || got != want[k] {
			t.Errorf("Get(%q) = %q, %v; want %q", k, got, err, want[k])
		}
	}
	c.SearchHistory = "off"
	if got, _ := c.Get("search_history"); got != "off" {
		t.Errorf("off must read back as off, got %q", got)
	}
	c.UpdateCheck = "off"
	if got, _ := c.Get("update_check"); got != "off" {
		t.Errorf("update_check off must read back as off, got %q", got)
	}
	if _, err := c.Get("nope"); err == nil {
		t.Error("an unknown key must be an error")
	}
}
