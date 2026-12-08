package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Why a discovered tracker cannot be read, worked out from the files in its folder (stats and one small file;
// no process, nothing written). Several dozen "unreadable" trackers on a developer machine are the same cause:
// a repository that commits its .beads configuration, so every clone and git worktree has the folder but not
// the database, which beads keeps out of git.
const (
	ProblemNoDatabase     = "no_database" // the tracker's files are here, its database was never created on this machine
	ProblemWorktree       = "worktree"    // the same, in a linked git worktree: a copy of a repository's tracker
	ProblemServerDown     = "server_down" // the tracker uses a database server and it is not running
	maxTrackerMetaBytes   = 64 << 10
	suggestExcludeCommand = "abacus config add exclude "
)

// TrackerProblem is a plain reason for an unreadable tracker and the one thing to do about it. Kind is "" when
// the folder explains nothing (the tool's own error then stands).
type TrackerProblem struct {
	Kind    string `json:"kind,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Suggest string `json:"suggest,omitempty"` // one command to run; it is never run by abacus on its own
}

type trackerMeta struct {
	Backend  string `json:"backend"`
	DoltMode string `json:"dolt_mode"`
}

// DiagnoseTracker looks at dir's .beads folder. A server-mode tracker is only diagnosed once a read has
// failed (readErr), because whether its server runs is only known by trying.
func DiagnoseTracker(dir string, readErr error) TrackerProblem {
	b, err := readSmall(filepath.Join(dir, ".beads", "metadata.json"))
	if err != nil {
		return TrackerProblem{}
	}
	var m trackerMeta
	if json.Unmarshal(b, &m) != nil {
		return TrackerProblem{}
	}
	q := Sanitize(dir)
	if m.DoltMode == "server" {
		if readErr == nil {
			return TrackerProblem{}
		}
		return TrackerProblem{Kind: ProblemServerDown, Reason: "its database server is not running",
			Suggest: "abacus tool bd --tracker " + q + " dolt start"}
	}
	if m.Backend != "dolt" { // only the layout beads writes today is judged; anything older or unknown is left to bd
		return TrackerProblem{}
	}
	for _, rel := range []string{"embeddeddolt", "dolt", "redirect"} { // any of these means bd has data or follows a link: not ours to judge
		if _, err := os.Lstat(filepath.Join(dir, ".beads", rel)); err == nil {
			return TrackerProblem{}
		}
	}
	if fi, err := os.Lstat(filepath.Join(dir, ".git")); err == nil && fi.Mode().IsRegular() {
		return TrackerProblem{Kind: ProblemWorktree, Reason: "a git worktree with the tracker's files but no database (the database is not kept in git)",
			Suggest: suggestExcludeCommand + q}
	}
	return TrackerProblem{Kind: ProblemNoDatabase, Reason: "its tracker files are here but its database was never created on this machine",
		Suggest: "abacus tool bd --tracker " + q + " bootstrap"}
}

// NoDatabase says the tracker certainly has no database, so reading it can only fail: the read is skipped.
func (p TrackerProblem) NoDatabase() bool {
	return p.Kind == ProblemNoDatabase || p.Kind == ProblemWorktree
}

// ExplainRead is err made plain when the folder says why: the tool's own words ("no tracker found here",
// "bd export exited 1") name no cause and no way out. A timeout or a cut-off read keeps its own text.
func ExplainRead(p Project, err error) error {
	if err == nil || errors.Is(err, ErrNotRead) || strings.HasPrefix(err.Error(), "took longer") {
		return err
	}
	if d := DiagnoseTracker(p.Dir, err); d.Kind != "" {
		return errors.New(d.Reason)
	}
	return err
}

func readSmall(path string) ([]byte, error) {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxTrackerMetaBytes {
		return nil, errors.New("not readable")
	}
	return os.ReadFile(path)
}
