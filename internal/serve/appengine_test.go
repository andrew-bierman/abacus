package serve_test

import (
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The Mac app tells the engine its version at the handshake; the doctor says when the two differ.
func TestDoctorComparesAppAndEngineVersions(t *testing.T) {
	for _, tc := range []struct{ app, status, fix string }{
		{"0.0.0-serve", "ok", ""}, {"0.20.0", "warn", "quit Abacus and open it again"},
	} {
		c := startClient(t, newFixture(t).cfg)
		c.call("initialize", map[string]any{"protocol_version": 1, "client": map[string]any{"name": "Abacus", "version": tc.app}})
		var r core.Report
		c.call("doctor", nil).into(t, &r)
		var got *core.Check
		for _, m := range r.Modules {
			for i, ch := range m.Checks {
				if ch.Name == "app and engine" {
					got = &m.Checks[i]
				}
			}
		}
		if got == nil || string(got.Status) != tc.status || !strings.Contains(got.Fix, tc.fix) {
			t.Fatalf("app %s: check = %+v, want status %s with fix containing %q", tc.app, got, tc.status, tc.fix)
		}
	}
	// Another client names no app: no row.
	c := startClient(t, newFixture(t).cfg)
	c.init()
	var r core.Report
	c.call("doctor", nil).into(t, &r)
	for _, m := range r.Modules {
		for _, ch := range m.Checks {
			if ch.Name == "app and engine" {
				t.Fatalf("a client that is not the app got an app-and-engine check: %+v", ch)
			}
		}
	}
}
