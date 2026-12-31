package tui

import (
	"regexp"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/core/modtest"
)

// toolName is a provider's binary name anywhere in a tab body. The domain sentences say "message
// board" in prose, which is not the tool, so that phrase is removed before the lowercase check.
var (
	toolName       = regexp.MustCompile(`(?i)\b(bd|lambe|beads-lease|bv|abtop)\b`)
	boardTool      = regexp.MustCompile(`\bboard\b`)
	messageBoard   = regexp.MustCompile(`message board`)
	addonInstallRE = regexp.MustCompile(`(?s)abacus addon\s+install [a-z-]+`)
)

// absentEverything is a development build where no tool is usable: every built-in is Absent.
func absentEverything() []core.Entry {
	var es []core.Entry
	for _, id := range core.KnownTools {
		es = append(es, core.Entry{Module: &modtest.Fake{IDStr: id}, Detection: core.Detection{State: core.Absent, Detail: id + " not found"}})
	}
	return es
}

// The UI never names a tool in a tab body. Doctor keeps the tool names, so it is not checked here.
func TestNonDoctorTabsNeverNameAToolWhenAbsent(t *testing.T) {
	for _, sz := range [][2]int{{80, 24}, {40, 12}} {
		for _, k := range []string{"1", "2", "3", "4", "5"} {
			m := press(sized(New(absentEverything(), WithTheme(asciiTheme()), WithFullView(noFullView)), sz[0], sz[1]), k)
			view := m.View()
			// The one fix names the tool; drop the how-to-connect line and its wrapped continuation.
			var kept []string
			skipNext := false
			for _, line := range strings.Split(view, "\n") {
				if skipNext {
					skipNext = false
					continue
				}
				if strings.Contains(line, "how to connect") {
					skipNext = true
					continue
				}
				kept = append(kept, line)
			}
			view = strings.Join(kept, "\n")
			if bad := toolName.FindString(view); bad != "" {
				t.Errorf("tab %s %dx%d names tool %q:\n%s", k, sz[0], sz[1], bad, view)
			}
			if bad := boardTool.FindString(messageBoard.ReplaceAllString(view, "")); bad != "" {
				t.Errorf("tab %s %dx%d names tool %q:\n%s", k, sz[0], sz[1], bad, view)
			}
		}
	}
}
