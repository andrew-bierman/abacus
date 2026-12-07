package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMatchQueues(t *testing.T) {
	root := t.TempDir()
	a, b, c := filepath.Join(root, "a"), filepath.Join(root, "b"), filepath.Join(root, "c")
	for _, d := range []string{a, b, c} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(root, "link-to-a")
	if err := os.Symlink(a, link); err != nil {
		t.Fatal(err)
	}
	ws := []ProjectInfo{{Name: "a", Dir: a}, {Name: "b", Dir: b, LambeConfig: filepath.Join(b, ".lambe", "config.yaml")}, {Name: "c", Dir: c}}
	MatchQueues(ws, []GlobalQueue{
		{Instance: "q1", ProjectDir: link, Queued: 3},                                    // project_dir, through a symlink
		{Instance: "q2", ConfigPath: filepath.Join(b, ".lambe", "config.yaml")},          // older tool: config_path only
		{Instance: "q3", ConfigPath: "/home/u/.config/lambe/config.yaml"},                // user-level config: no project
		{Instance: "q4", ProjectDir: b, ConfigPath: "/elsewhere/config.yaml", Queued: 1}, // project_dir wins over config_path
	})
	if len(ws[0].Queues) != 1 || ws[0].Queues[0].Instance != "q1" || ws[0].Queues[0].Queued != 3 {
		t.Errorf("a: %+v", ws[0].Queues)
	}
	if len(ws[1].Queues) != 2 || ws[1].Queues[0].Instance != "q2" || ws[1].Queues[1].Instance != "q4" {
		t.Errorf("b: %+v", ws[1].Queues)
	}
	if len(ws[2].Queues) != 0 {
		t.Errorf("c: %+v", ws[2].Queues)
	}
	MatchQueues(ws, nil) // no fields, no queues: nothing changes
}
