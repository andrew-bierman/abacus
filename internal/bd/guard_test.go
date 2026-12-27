package bd

import (
	"errors"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestReadAllowlistIsExact(t *testing.T) {
	ok := [][]string{
		{"--readonly", "version", "--json"},
		{"--readonly", "status", "--json", "--no-activity"},
		{"--readonly", "list", "--json", "--brief", "--all", "--sort", "updated", "--flat", "-n", "8"},
		{"-C", "/trk", "--readonly", "version", "--json"},
		{"--readonly", "show", "tt-1", "--json"},
		{"-C", "/trk", "--readonly", "show", "tt-1.2", "--json"},
		{"--readonly", "export"},
		{"-C", "/trk", "--readonly", "export"},
	}
	for _, a := range ok {
		if !readAllowed(a, "/trk") {
			t.Errorf("read should be allowed: %v", a)
		}
	}
	bad := [][]string{
		{"version", "--json"},                 // not readonly
		{"--readonly", "create", "--title=x"}, // a write
		{"--readonly", "list", "--json", "--all"},
		{"-C", "/other", "--readonly", "version", "--json"},
		{"-C", "/trk", "-C", "/trk", "--readonly", "version", "--json"},
		{"--readonly", "sync"},
		{"--readonly", "show", "--force", "--json"},
		{"--readonly", "show", "tt-1"},
		{"export"},                                  // not readonly
		{"--readonly", "export", "-o", "out.jsonl"}, // writes a file
		{"--readonly", "export", "--all"},
		{"-C", "/other", "--readonly", "export"},
		{"--readonly", "show", "tt-1", "tt-2", "--json"},
		{"show", "tt-1", "--json"},
		{"export"},                                     // not readonly
		{"--readonly", "export", "-o", "out.jsonl"},    // would write a file
		{"--readonly", "export", "--all"},              // infrastructure records
		{"--readonly", "export", "--include-memories"}, // agent memories
		{"--readonly", "export", "--json"},
		{"--readonly", "export", "export"},
		{"-C", "/other", "--readonly", "export"},
		{},
	}
	for _, a := range bad {
		if readAllowed(a, "/trk") {
			t.Errorf("read should be refused: %v", a)
		}
	}
	if writeAllowed([]string{"--readonly", "export"}, "") || writeAllowed([]string{"export"}, "") {
		t.Error("export is a read, never a write")
	}
	if readAllowed([]string{"-C", "/trk", "--readonly", "version", "--json"}, "") {
		t.Error("-C only with a configured dir")
	}
}

func TestWriteAllowlistIsPerVerbAndExact(t *testing.T) {
	ok := [][]string{
		{"create", "--json", "--title=new thing"},
		{"create", "--json", "--title=x", "--description=a\nb", "--priority=1", "--type=bug"},
		{"update", "tt-1", "--json", "--title=x"},
		{"update", "tt-1", "--json", "--status=in_progress", "--if-status=open", "--priority=0"},
		{"update", "tt-1", "--json", "--status=blocked", "--if-status=in_progress"},
		{"update", "tt-1", "--json", "--status=open", "--if-status=pinned"},
		{"reopen", "tt-1", "--json"},
		{"reopen", "tt-1", "--json", "--reason=back"},
		{"close", "tt-1", "--json"},
		{"close", "tt-1", "--json", "--reason=done"},
		{"-C", "/trk", "close", "tt-1", "--json"},
	}
	for _, a := range ok {
		if !writeAllowed(a, "/trk") && !(a[0] != "-C" && writeAllowed(a, "")) {
			t.Errorf("write should be allowed: %v", a)
		}
	}
	bad := [][]string{
		{"create", "--json"},                         // no title
		{"create", "--json", "--title=x", "--force"}, // unlisted flag
		{"create", "--json", "--title=x", "--priority=9"},
		{"create", "--json", "--title=x", "--type=bogus"},
		{"create", "--json", "--title=a", "--title=b"},  // duplicate
		{"create", "--json", "--title", "x"},            // value as separate arg
		{"create", "--title=x"},                         // no --json
		{"update", "--force", "--json", "--title=x"},    // flag-like id
		{"update", "tt-1", "--json"},                    // nothing to change
		{"update", "tt-1", "--json", "--status=closed"}, // closing is close's job
		{"update", "tt-1", "--json", "--claim"},
		{"close", "tt-1", "--json", "--force"},
		{"close", "tt-1", "--json", "--force=true"},
		{"update", "tt-1", "--json", "--claim=1"},
		{"update", "tt-1", "--json", "--title=x", "--force=true"},
		{"close", "tt-1", "tt-2", "--json"}, // one id at a time
		{"close", "--json"},
		{"delete", "tt-1", "--json"},
		{"sync"},
		// the card-move verb: the guard is mandatory, exact and never from closed
		{"update", "tt-1", "--json", "--status=in_progress"},                                     // no guard
		{"update", "tt-1", "--json", "--title=x", "--if-status=open"},                            // guard without a status
		{"update", "tt-1", "--json", "--status=open", "--if-status=closed"},                      // closed leaves via reopen
		{"update", "tt-1", "--json", "--status=open", "--if-status="},                            // empty guard
		{"update", "tt-1", "--json", "--status=open", "--if-status=a b"},                         // not a status
		{"update", "tt-1", "--json", "--status=open", "--if-status=--force"},                     // flag-like value
		{"update", "tt-1", "--json", "--status=blocked", "--if-status=open", "--force"},          // never --force
		{"update", "tt-1", "--json", "--status=blocked", "--if-status=open", "--claim"},          // never --claim
		{"update", "tt-1", "--json", "--status=blocked", "--if-status=open", "--if-status=open"}, // duplicate
		{"update", "tt-1", "--json", "--status=blocked", "--if-status", "open"},                  // value as separate arg
		{"update", "tt-1", "--json", "--status=blocked", "--if-assignee=x"},                      // another guard is not this verb
		{"reopen", "tt-1", "--json", "--force"},
		{"reopen", "tt-1", "tt-2", "--json"},
		{"reopen", "--json"},
		{"reopen", "tt-1"},
		{"-C", "/other", "close", "tt-1", "--json"},
		{},
	}
	for _, a := range bad {
		if writeAllowed(a, "") || writeAllowed(a, "/trk") {
			t.Errorf("write should be refused: %v", a)
		}
	}
	if writeAllowed([]string{"-C", "/trk", "close", "tt-1", "--json"}, "") {
		t.Error("-C only with a configured dir")
	}
}

func TestReadAndWriteAllowlistsAreDisjoint(t *testing.T) {
	if writeAllowed([]string{"--readonly", "list", "--json"}, "") || readAllowed([]string{"close", "tt-1", "--json"}, "") {
		t.Fatal("a read argv must not pass the write list and vice versa")
	}
}

// No tracker selected means no write can name where it goes: bd would create state of its own
// in the working directory or the home directory. Every non-init op is refused before an argv exists.
func TestBuildTaskArgvRefusesWritesWithoutATracker(t *testing.T) {
	t.Chdir(t.TempDir())
	p2, who := 2, "mei"
	changes := []core.TaskChange{
		{Op: core.TaskCreate, Title: "x"},
		{Op: core.TaskUpdate, ID: "tt-1", Title: "x", Status: "blocked", IfStatus: "open"},
		{Op: core.TaskClose, ID: "tt-1", Reason: "done"},
		{Op: core.TaskReopen, ID: "tt-1"},
		{Op: core.TaskLabelAdd, ID: "tt-1", Label: "ui"},
		{Op: core.TaskLabelRemove, ID: "tt-1", Label: "ui"},
		{Op: core.TaskPriority, ID: "tt-1", Priority: &p2},
		{Op: core.TaskAssign, ID: "tt-1", Assignee: &who},
		{Op: core.TaskDepAdd, ID: "tt-1", Blocker: "tt-2"},
		{Op: core.TaskDepRemove, ID: "tt-1", Blocker: "tt-2"},
		{Op: core.TaskAddComment, ID: "tt-1", Text: "hi"},
	}
	m := New(Options{})
	for _, ch := range changes {
		argv, err := m.BuildTaskArgv(ch)
		if err == nil {
			t.Errorf("%s built %v without a tracker", ch.Op, argv)
			continue
		}
		var nc *core.NotConnectedError
		if !errors.As(err, &nc) || !strings.Contains(err.Error(), noTrackerText) {
			t.Errorf("%s: err = %v, want a not-connected error naming the missing tracker", ch.Op, err)
		}
	}
	// A configured tracker directory still builds the same write with -C.
	got, err := New(Options{Dir: "/trk"}).BuildTaskArgv(core.TaskChange{Op: core.TaskCreate, Title: "x"})
	if err != nil || strings.Join(got, "|") != "bd|-C|/trk|create|--json|--title=x" {
		t.Fatalf("%v %v", got, err)
	}
}
