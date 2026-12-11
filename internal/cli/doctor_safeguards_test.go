package cli_test

import (
	"encoding/json"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestPlatformSafeguardDoctor(t *testing.T) {
	t.Setenv("ABACUS_DEMO", "")
	mods := []core.Module{core.NewConfigCheck(core.ConfigStore{Path: filepath.Join(t.TempDir(), "config.json")})}
	code, reportJSON, stderr := run(t, mods, "doctor", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("JSON Doctor exit %d, stderr %q", code, stderr)
	}
	var report core.Report
	if err := json.Unmarshal([]byte(reportJSON), &report); err != nil {
		t.Fatal(err)
	}
	if report.SchemaVersion != 1 || len(report.Modules) != 1 || report.Modules[0].ID != "config" {
		t.Fatalf("unexpected Doctor report: %s", reportJSON)
	}

	code, reportText, stderr := run(t, mods, "doctor")
	if code != 0 || stderr != "" {
		t.Fatalf("text Doctor exit %d, stderr %q", code, stderr)
	}
	const unixFix = "use an Abacus build with Unix safeguards, such as Linux or macOS"
	const lambeFix = "use an Abacus build for Linux or macOS to discover Lambe processes"
	lambeUnavailable := true
	switch runtime.GOOS {
	case "linux", "darwin", "android", "ios":
		lambeUnavailable = false
	}
	for _, want := range []struct {
		name, reason, fix string
		warn              bool
	}{
		{"locked state writes", "file locks", unixFix, !core.UnixSafeguardsAvailable},
		{"workspace repair", "workspace lock", unixFix, !core.UnixSafeguardsAvailable},
		{"embedded cache coordination", "cache locks", unixFix, !core.UnixSafeguardsAvailable},
		{"ownership and tracker trust", "ownership and permission checks", unixFix, !core.UnixSafeguardsAvailable},
		{"live Beads fingerprints", "nonblocking reads that do not follow symbolic links", unixFix, !core.UnixSafeguardsAvailable},
		{"guarded subprocesses", "process-group control", unixFix, !core.UnixSafeguardsAvailable},
		{"Lambe process probes", "liveness and identity cannot be verified", lambeFix, lambeUnavailable},
	} {
		t.Run(want.name, func(t *testing.T) {
			var matches []core.Check
			for _, check := range report.Modules[0].Checks {
				if check.Name == want.name {
					matches = append(matches, check)
				}
			}
			if !want.warn {
				if len(matches) != 0 || strings.Contains(reportText, want.name) {
					t.Fatalf("warning for available capability: %v\n%s", matches, reportText)
				}
				return
			}
			if len(matches) != 1 || matches[0].Status != core.StatusWarn ||
				!strings.Contains(matches[0].Detail, want.reason) || matches[0].Fix != want.fix {
				t.Fatalf("unexpected JSON warning: %v", matches)
			}
			check := matches[0]
			before, warning, found := strings.Cut(reportText, check.Name)
			if !found || !strings.HasSuffix(before, "  warn  ") ||
				!strings.HasPrefix(strings.TrimLeft(warning, " "), check.Detail+"\n        fix: "+check.Fix+"\n") {
				t.Fatalf("unexpected text Doctor output: %s", reportText)
			}
		})
	}
	if checks := report.Modules[0].Checks; len(checks) == 0 || checks[0].Name != "settings" || checks[0].Status != core.StatusOK {
		t.Fatalf("expected a healthy settings check, got %v", checks)
	}
}
