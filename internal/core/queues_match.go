package core

import (
	"context"
	"path/filepath"
)

// GlobalQueue is one Queues daemon as `lambe global --json` lists it: which daemon, the config file it
// loaded and, when that is a project's own config, the project folder. Older tools print neither field, so
// both may be empty, and then the queue is tied to no project.
type GlobalQueue struct {
	Instance   string
	Machine    string
	ConfigPath string
	ProjectDir string
	Queued     int
}

// GlobalQueueSource is the optional ability of a Queues provider to list every daemon on this machine.
type GlobalQueueSource interface {
	GlobalQueues(ctx context.Context) ([]GlobalQueue, error)
}

// ProjectQueue is a Queues daemon matched to a workspace: shown in `abacus workspaces`, read only.
type ProjectQueue struct {
	Instance string `json:"instance"`
	Machine  string `json:"machine,omitempty"`
	Queued   int    `json:"queued"`
}

// samePath reports whether two absolute paths name the same place, looking through symlinks.
func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, ea := filepath.EvalSymlinks(a)
	rb, eb := filepath.EvalSymlinks(b)
	return ea == nil && eb == nil && ra == rb
}

// MatchQueues sets each workspace's Queues from the daemons whose project_dir is the workspace folder, or,
// when a daemon reports no project_dir, whose config_path is the workspace's own .lambe/config.yaml. A
// daemon on a user-level config matches nothing: it is not guessed from tracker paths.
func MatchQueues(ws []ProjectInfo, qs []GlobalQueue) {
	for i := range ws {
		for _, q := range qs {
			hit := false
			if q.ProjectDir != "" {
				hit = samePath(q.ProjectDir, ws[i].Dir)
			} else {
				hit = samePath(q.ConfigPath, ws[i].LambeConfig)
			}
			if hit {
				ws[i].Queues = append(ws[i].Queues, ProjectQueue{Instance: Sanitize(q.Instance), Machine: Sanitize(q.Machine), Queued: q.Queued})
			}
		}
	}
}
