package agents

import (
	"encoding/binary"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

const testBlock = "block:01a2c3c9-8a9d-7a14-9bba-be419acdbbfb"

func TestRexBlockOf(t *testing.T) {
	for env, want := range map[string]string{
		"HOME=/h\x00REX_BLOCK=" + testBlock + "\x00X=1\x00": testBlock,
		"REX_BLOCK=" + testBlock:                            testBlock,
		"REX_BLOCK=block:x; rm -rf ~\x00":                   "",
		"REX_BLOCK=\x00":                                    "",
		"NOT_REX_BLOCK=" + testBlock + "\x00":               "",
		"":                                                  "",
	} {
		if got := rexBlockOf([]byte(env)); got != want {
			t.Errorf("%q: %q, want %q", env, got, want)
		}
	}
}

// What an Omnigent session starts inherits its id, and is not the session.
func TestOmnigentSessionIsTheAgentItselfNotWhatItRuns(t *testing.T) {
	const id = "0a1b2c3d4e5f60718293a4b5c6d7e8f9"
	if got := omnigentSessionOf([]byte("A=1\x00OMNIGENT_TERMINAL_LAUNCH_SESSION_ID=" + id + "\x00")); got != id {
		t.Errorf("id = %q", got)
	}
	if got := omnigentSessionOf([]byte("OMNIGENT_TERMINAL_LAUNCH_SESSION_ID=x; rm -rf ~\x00")); got != "" {
		t.Errorf("a value of another shape: %q", got)
	}
	procs := map[int]Proc{10: {PPID: 1}, 11: {PPID: 10, OmnigentSession: id}, 12: {PPID: 11}, 13: {PPID: 12, OmnigentSession: id}, 14: {PPID: 11, OmnigentSession: "another-session"}}
	for pid, want := range map[int]string{10: "", 11: id, 12: "", 13: "", 14: "another-session"} {
		if got := launchedSession(pid, procs); got != want {
			t.Errorf("pid %d: %q, want %q", pid, got, want)
		}
	}
}

func TestProcargsEnvironSkipsArguments(t *testing.T) {
	other := "block:00000000-0000-0000-0000-000000000000"
	buf := binary.LittleEndian.AppendUint32(nil, 2)
	buf = append(buf, "/bin/claude\x00\x00\x00claude\x00REX_BLOCK="+other+"\x00REX_BLOCK="+testBlock+"\x00\x00"...)
	if got := rexBlockOf(procargsEnviron(buf)); got != testBlock {
		t.Fatalf("got %q", got)
	}
	for _, bad := range [][]byte{nil, {1, 0}, {9, 0, 0, 0, 'a', 0, 'b', 0}, {255, 255, 255, 255, 'a', 0}} {
		if got := procargsEnviron(bad); got != nil {
			t.Errorf("%v: %q", bad, got)
		}
	}
}

func TestTermOfPrefersRex(t *testing.T) {
	panes := []Pane{{PID: 400, ID: "%1", Target: "work:0.0"}}
	for name, tc := range map[string]struct {
		parents []string // names of the ancestors of the agent (pid 500), nearest first; the second is pid 400
		block   string
		listed  bool // whether tmux lists pid 400 as a pane
		want    string
	}{
		"rex block":                  {[]string{"bash", "rex", "systemd"}, testBlock, false, core.TermRex},
		"rex server in a tmux pane":  {[]string{"bash", "rex", "bash", "tmux: server"}, testBlock, true, core.TermRex},
		"tmux started from rex":      {[]string{"bash", "bash", "tmux: server"}, testBlock, true, core.TermTmux},
		"tmux without rex":           {[]string{"bash", "bash", "tmux: server"}, "", true, core.TermTmux},
		"inherited, pane not listed": {[]string{"tmux", "init"}, testBlock, false, ""},
		"inherited through screen":   {[]string{"bash", "screen"}, testBlock, false, ""},
		"macOS login shell":          {[]string{"-zsh", "login", "rex"}, testBlock, false, core.TermRex},
		"detached from its block":    {[]string{"bash", "code", "systemd"}, testBlock, false, ""},
	} {
		procs := map[int]Proc{500: {PPID: 401, RexBlock: tc.block}}
		pids := []int{401, 400, 399, 398}
		for i, n := range tc.parents {
			p := Proc{Name: n}
			if i+1 < len(tc.parents) {
				p.PPID = pids[i+1]
			}
			procs[pids[i]] = p
		}
		var listed []Pane
		if tc.listed {
			listed = panes
		}
		got := termOf(500, procs, listed)
		kind := ""
		if got != nil {
			kind = got.Kind
		}
		if kind != tc.want {
			t.Errorf("%s: %q, want %q", name, kind, tc.want)
		}
		if kind == core.TermRex && (got.Ref != testBlock || got.Command != "rex focus -s "+testBlock+" "+testBlock) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
