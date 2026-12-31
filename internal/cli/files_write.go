package cli

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/trackerstore"
	"github.com/andrew-bierman/taskstore"
)

// filesWriter is the TaskWriter for the default files tracker: `tasks create`
// where nothing is configured or detected (no bd, no .beads). It encodes the
// change as argv like the bd writer, then applies it through taskstore's
// files adapter. Only create is supported; other verbs keep the
// not-connected path.
type filesWriter struct{ dir string }

func (w filesWriter) TrackerDir() string { return w.dir }

func (w filesWriter) BuildTaskArgv(ch core.TaskChange) ([]string, error) {
	if ch.Op != core.TaskCreate {
		return nil, fmt.Errorf("files tracker: only create is supported, not %s", ch.Op)
	}
	if strings.TrimSpace(ch.Title) == "" {
		return nil, errors.New("a title is required")
	}
	argv := []string{"files", "create", "--title", ch.Title}
	if ch.Description != "" {
		argv = append(argv, "--description", ch.Description)
	}
	if ch.Type != "" {
		argv = append(argv, "--type", ch.Type)
	}
	if ch.Priority != nil {
		argv = append(argv, "--priority", strconv.Itoa(*ch.Priority))
	}
	return argv, nil
}

func (w filesWriter) RunTask(ctx context.Context, argv []string) (core.TaskResult, error) {
	if len(argv) < 4 || argv[0] != "files" || argv[1] != "create" || argv[2] != "--title" {
		return core.TaskResult{}, errors.New("refused: not an allowed files create")
	}
	var in taskstore.CreateInput
	for i := 2; i < len(argv); i++ {
		switch argv[i] {
		case "--title":
			if i+1 >= len(argv) {
				return core.TaskResult{}, errors.New("files create: --title needs a value")
			}
			in.Title = argv[i+1]
			i++
		case "--description":
			if i+1 >= len(argv) {
				return core.TaskResult{}, errors.New("files create: --description needs a value")
			}
			in.Description = argv[i+1]
			i++
		case "--type":
			if i+1 >= len(argv) {
				return core.TaskResult{}, errors.New("files create: --type needs a value")
			}
			in.Type = argv[i+1]
			i++
		case "--priority":
			if i+1 >= len(argv) {
				return core.TaskResult{}, errors.New("files create: --priority needs a value")
			}
			n, err := strconv.Atoi(argv[i+1])
			if err != nil {
				return core.TaskResult{}, fmt.Errorf("files create: bad priority %q", argv[i+1])
			}
			in.Priority = &n
			i++
		default:
			return core.TaskResult{}, fmt.Errorf("refused: unexpected files create flag %q", argv[i])
		}
	}
	if strings.TrimSpace(in.Title) == "" {
		return core.TaskResult{}, errors.New("a title is required")
	}
	store, err := trackerstore.OpenWritable(w.dir, "")
	if err != nil {
		return core.TaskResult{}, err
	}
	t, err := store.Create(ctx, in)
	if err != nil {
		return core.TaskResult{}, err
	}
	return core.TaskResult{ID: t.ID, Title: t.Title, Status: string(t.Status)}, nil
}
