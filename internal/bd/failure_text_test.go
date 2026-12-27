package bd

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

const permWarning = "Warning: /x/.beads has permissions 0755 (recommended: 0700). Run: chmod 700 /x/.beads\n"

// bd warns about the permissions of .beads on every run in a cloned repository, before it says why it failed: the
// reason is what the person needs.
func TestAWarningDoesNotHideWhyBdFailed(t *testing.T) {
	dir := trackerDir(t)
	closeArgv := []string{"bd", "-C", dir, "close", "tt-1", "--json"}
	for name, c := range map[string]struct{ errOut, want string }{
		"plain": {permWarning + "cannot close blocked issue: tt-1 (use --force to override)\n", "cannot close blocked issue"},
		"json":  {permWarning + "{\n  \"error\": \"database not initialized\"\n}\n", "database not initialized"},
		"two":   {permWarning + "\nwarning: another\nError: failed to open database\n", "failed to open database"},
		"alone": {permWarning, "permissions 0755"}, // better than nothing
	} {
		m := splitMod(splitRun{"close": {errOut: c.errOut, exit: 1}, "status": {errOut: c.errOut, exit: 1}}, dir)
		_, err := m.RunTask(context.Background(), closeArgv)
		if err == nil || !strings.Contains(err.Error(), c.want) || errors.Is(err, core.ErrOutcomeUnknown) {
			t.Errorf("%s write: %v", name, err)
		}
		if name != "alone" && strings.Contains(err.Error(), "permissions") {
			t.Errorf("%s write still leads with the warning: %v", name, err)
		}
		if _, err := m.Tasks(context.Background()); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s read: %v", name, err)
		}
	}
}

// bd commits a change before its version commit: when only the second fails, the change is there, so "not applied"
// would invite a retry that posts a comment twice.
func TestAWriteWhoseVersionCommitFailedIsUnknown(t *testing.T) {
	dir := trackerDir(t)
	for name, c := range map[string]struct {
		argv        []string
		verb        string
		out, errOut string
	}{
		"comment":       {[]string{"comment", "tt-1", "--json", "--", "hi"}, "comment", `{"error":"failed to commit: disk full","schema_version":1}`, ""},
		"close":         {[]string{"close", "tt-1", "--json"}, "close", "[{\"id\":\"tt-1\",\"status\":\"closed\"}]\n{\"error\":\"failed to commit: disk full\"}", ""},
		"indeterminate": {[]string{"close", "tt-1", "--json"}, "close", "", permWarning + "Error: write commit result indeterminate: i/o error\n"},
	} {
		m := splitMod(splitRun{c.verb: {out: c.out, errOut: c.errOut, exit: 1}}, dir)
		_, err := m.RunTask(context.Background(), append([]string{"bd", "-C", dir}, c.argv...))
		if !errors.Is(err, core.ErrOutcomeUnknown) || strings.Contains(core.DescribeWriteError(err), "not applied") {
			t.Errorf("%s: %v", name, err)
		}
		if name == "comment" && !strings.Contains(err.Error(), "comments before retrying") {
			t.Errorf("a comment is not idempotent: %v", err)
		}
	}
}

// slowVersion answers `version` after wait, unless its context ends first.
type slowVersion struct{ wait time.Duration }

func (s slowVersion) Run(ctx context.Context, _ string, _ ...string) ([]byte, int, error) {
	select {
	case <-time.After(s.wait):
		b, _ := json.Marshal(map[string]any{"version": "1.3.4", "schema_version": supportedSchema})
		return b, 0, nil
	case <-ctx.Done():
		return nil, -1, core.ErrCanceled
	}
}

// The registry gives a slow tool one longer try: the module's own, shorter limit must not end it.
func TestTheLongerDetectionTryIsNotCutShort(t *testing.T) {
	m := New(Options{Runner: slowVersion{100 * time.Millisecond}, LookPath: found, Timeout: 20 * time.Millisecond})
	if d := m.Detect(context.Background()); d.State != core.Broken {
		t.Fatalf("the usual try: %+v", d)
	}
	if d := m.Detect(core.WithExecTimeout(context.Background(), 5*time.Second)); d.State != core.Ready {
		t.Fatalf("the longer try: %+v", d)
	}
}

// bd reads the value "-" as "take it from stdin".
func TestADescriptionOfOnlyADashIsRefused(t *testing.T) {
	for _, ch := range []core.TaskChange{{Op: core.TaskCreate, Title: "t", Description: "-"}, {Op: core.TaskUpdate, ID: "tt-1", Description: "-"}} {
		if a, err := TaskArgv(ch, "", ""); err == nil || !strings.Contains(err.Error(), "stdin") {
			t.Errorf("%s: %q %v", ch.Op, a, err)
		}
	}
	if writeAllowed([]string{"create", "--json", "--title=t", "--description=-"}, "") || writeAllowed([]string{"update", "tt-1", "--json", "--description=-"}, "") {
		t.Error("the allowlist lets it through")
	}
	if !writeAllowed([]string{"create", "--json", "--title=t", "--description=- item"}, "") {
		t.Error("a text that only starts with a dash is fine")
	}
}

// A re-read that ran out of time says so by type, so a front end can offer to try again.
func TestAReReadThatRanOutOfTimeIsATimeout(t *testing.T) {
	m := New(Options{Runner: &cutOff{}, LookPath: found, Dir: trackerDir(t), Timeout: 10 * time.Millisecond})
	m.SetFound(core.Found{Bin: "/fake/bd"})
	if _, err := m.ReadTask(context.Background(), "tt-1"); core.CodeFor(err) != core.CodeTimeout {
		t.Fatalf("%v: %s", err, core.CodeFor(err))
	}
}
