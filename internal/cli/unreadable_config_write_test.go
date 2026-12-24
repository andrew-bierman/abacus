package cli_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
)

// runMeta runs one command with a registry carrying the given metadata and environment.
func runMeta(t *testing.T, mods []core.Module, meta core.RegistryMeta, env map[string]string, args ...string) (int, string, string, *memAudit) {
	t.Helper()
	var out, errOut bytes.Buffer
	au := &memAudit{}
	code := cli.Run(args, cli.Deps{
		Out: &out, Err: &errOut, In: strings.NewReader(""), Audit: au, Version: "t",
		Getenv: func(k string) string { return env[k] },
		Build:  func(cli.Options) *core.Registry { return core.NewRegistryWithMeta(meta, mods...) },
	})
	return code, out.String(), errOut.String(), au
}

// buildMetaFromOptions mirrors how app.Build derives the sources the CLI gate consumes.
func buildMetaFromOptions(env map[string]string, cfgErr error, mods []core.Module) func(cli.Options) *core.Registry {
	return func(o cli.Options) *core.Registry {
		meta := core.RegistryMeta{ConfigErr: cfgErr, TrackerSource: "config", BoardSource: "board_url (config)"}
		if o.Tracker != "" {
			meta.TrackerSource = "flag"
		} else if env["ABACUS_BD_DIR"] != "" {
			meta.TrackerSource = "env"
		}
		if env["ABACUS_BOARD_URL"] != "" {
			meta.BoardSource = "ABACUS_BOARD_URL"
		} else if env["BOARD_URL"] != "" {
			meta.BoardSource = "BOARD_URL"
		}
		return core.NewRegistryWithMeta(meta, mods...)
	}
}

func runMetaDynamic(t *testing.T, mods []core.Module, cfgErr error, env map[string]string, args ...string) (int, string, string, *memAudit) {
	t.Helper()
	var out, errOut bytes.Buffer
	au := &memAudit{}
	code := cli.Run(args, cli.Deps{
		Out: &out, Err: &errOut, In: strings.NewReader(""), Audit: au, Version: "t",
		Getenv: func(k string) string { return env[k] },
		Build:  buildMetaFromOptions(env, cfgErr, mods),
	})
	return code, out.String(), errOut.String(), au
}

var unreadableErr = errors.New("config /home/u/.abacus/config.json is not valid JSON")

// An unreadable global settings file refuses every Tasks and Board write path whose target did
// not come from a flag or environment variable: nothing runs, nothing is audited, and the error
// names the explicit ways to retarget.
func TestUnreadableConfigRefusesConfigDerivedWrites(t *testing.T) {
	for _, tc := range []struct {
		name string
		meta core.RegistryMeta
	}{
		{"config sources", core.RegistryMeta{ConfigErr: unreadableErr, TrackerSource: "config", BoardSource: "board_url (config)"}},
		{"here and default", core.RegistryMeta{ConfigErr: unreadableErr, TrackerSource: "here", BoardSource: "default"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, c := range []struct {
				args    []string
				wantEnv string
			}{
				{args: []string{"tasks", "close", "t-1", "--yes"}, wantEnv: "ABACUS_BD_DIR"},
				{args: []string{"tasks", "update", "t-1", "--title", "new", "--yes"}, wantEnv: "ABACUS_BD_DIR"},
				{args: []string{"tasks", "priority", "t-1", "1", "--yes"}, wantEnv: "ABACUS_BD_DIR"},
				{args: []string{"tasks", "bulk", "--ids", "t-1", "--op", "close", "--yes"}, wantEnv: "ABACUS_BD_DIR"},
				{args: []string{"board", "post", "dev", "hi", "--yes"}, wantEnv: "ABACUS_BOARD_URL"},
				{args: []string{"board", "reply", "17", "ack", "--yes"}, wantEnv: "ABACUS_BOARD_URL"},
			} {
				tm, bm := newTaskMod(), newBoardMod()
				mods := []core.Module{tm, bm}
				code, out, errOut, au := runMeta(t, mods, tc.meta, nil, c.args...)
				if code != core.ExitFail {
					t.Errorf("%v: exit %d, want refusal; out=%q err=%q", c.args, code, out, errOut)
				}
				if len(tm.ran) != 0 || len(bm.ran) != 0 || au.n != 0 {
					t.Errorf("%v: refused write must not run or audit: taskRan=%v boardRan=%v audit=%d", c.args, tm.ran, bm.ran, au.n)
				}
				if !strings.Contains(errOut, "global settings file could not be read") || !strings.Contains(errOut, c.wantEnv) || !strings.Contains(errOut, "nothing was written") {
					t.Errorf("%v: refusal must explain the unreadable config and explicit target: %q", c.args, errOut)
				}
			}
		})
	}
}

// Reads keep rendering after an unreadable config: only writes are gated.
func TestUnreadableConfigStillAllowsReads(t *testing.T) {
	meta := core.RegistryMeta{ConfigErr: unreadableErr, TrackerSource: "config", BoardSource: "board_url (config)"}
	code, out, errOut, _ := runMeta(t, []core.Module{newTaskMod(), newBoardMod()}, meta, nil, "tasks")
	if code != core.ExitOK || !strings.Contains(out, "Tasks") {
		t.Errorf("tasks read: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut, _ = runMeta(t, []core.Module{newTaskMod(), newBoardMod()}, meta, nil, "board")
	if code != core.ExitOK || !strings.Contains(out, "channel dev") {
		t.Errorf("board read: code=%d out=%q err=%q", code, out, errOut)
	}
}

// A --tracker flag or ABACUS_BD_DIR environment target is trusted even when the global config is
// unreadable; the same holds for ABACUS_BOARD_URL and BOARD_URL on Board writes.
func TestUnreadableConfigAllowsFlagAndEnvWriteTargets(t *testing.T) {
	dir := trackerDir(t)
	base := map[string]string{}

	t.Run("tasks create with --tracker", func(t *testing.T) {
		tm := newTaskMod()
		code, out, errOut, au := runMetaDynamic(t, []core.Module{tm}, unreadableErr, base, "tasks", "create", "--title", "x", "--tracker", dir, "--yes")
		if code != core.ExitOK || len(tm.ran) != 1 || au.n == 0 {
			t.Fatalf("code=%d ran=%v audit=%d out=%q err=%q", code, tm.ran, au.n, out, errOut)
		}
	})
	t.Run("tasks edit with --tracker", func(t *testing.T) {
		tm := newTaskMod()
		code, out, errOut, au := runMetaDynamic(t, []core.Module{tm}, unreadableErr, base, "tasks", "priority", "t-1", "1", "--tracker", dir, "--yes")
		if code != core.ExitOK || len(tm.ran) != 1 || au.n == 0 {
			t.Fatalf("code=%d ran=%v audit=%d out=%q err=%q", code, tm.ran, au.n, out, errOut)
		}
	})
	for _, tc := range []struct {
		name string
		env  map[string]string
		args []string
	}{
		{"tasks close with ABACUS_BD_DIR", map[string]string{"ABACUS_BD_DIR": dir}, []string{"tasks", "close", "t-1", "--yes"}},
		{"tasks bulk with ABACUS_BD_DIR", map[string]string{"ABACUS_BD_DIR": dir}, []string{"tasks", "bulk", "--ids", "t-1", "--op", "close", "--yes"}},
		{"board post with ABACUS_BOARD_URL", map[string]string{"ABACUS_BOARD_URL": "http://127.0.0.1:4100/api/board"}, []string{"board", "post", "dev", "hi", "--yes"}},
		{"board reply with BOARD_URL", map[string]string{"BOARD_URL": "http://127.0.0.1:4100/api/board"}, []string{"board", "reply", "17", "ack", "--yes"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tm, bm := newTaskMod(), newBoardMod()
			code, out, errOut, au := runMetaDynamic(t, []core.Module{tm, bm}, unreadableErr, tc.env, tc.args...)
			if code != core.ExitOK || (len(tm.ran)+len(bm.ran)) != 1 || au.n == 0 {
				t.Fatalf("code=%d taskRan=%v boardRan=%v audit=%d out=%q err=%q", code, tm.ran, bm.ran, au.n, out, errOut)
			}
		})
	}
}

// A readable config keeps allowing config-derived targets; the gate only triggers on an unreadable config.
func TestReadableConfigAllowsConfigDerivedWrites(t *testing.T) {
	meta := core.RegistryMeta{TrackerSource: "config", BoardSource: "board_url (config)"}
	tm, bm := newTaskMod(), newBoardMod()
	code, out, errOut, au := runMeta(t, []core.Module{tm, bm}, meta, nil, "tasks", "close", "t-1", "--yes")
	if code != core.ExitOK || len(tm.ran) != 1 || au.n == 0 {
		t.Fatalf("tasks: code=%d ran=%v audit=%d out=%q err=%q", code, tm.ran, au.n, out, errOut)
	}
	code, out, errOut, au = runMeta(t, []core.Module{tm, bm}, meta, nil, "board", "post", "dev", "hi", "--yes")
	if code != core.ExitOK || len(bm.ran) != 1 || au.n == 0 {
		t.Fatalf("board: code=%d ran=%v audit=%d out=%q err=%q", code, bm.ran, au.n, out, errOut)
	}
}
