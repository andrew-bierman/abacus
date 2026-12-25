package main

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The one write verified end to end over `abacus serve --stdio`: create, update and close a task in a throwaway
// bd tracker (temp dir, isolated HOME and XDG dirs), read each result back, and check the audit says it came
// from the Mac app. It needs bd and git on PATH and skips without them; nothing real is read or written.
func TestServeWritesATaskEndToEnd(t *testing.T) {
	bd, err := exec.LookPath("bd")
	if err != nil {
		t.Skip("bd is not installed")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	home, proj := t.TempDir(), t.TempDir()
	if real, err := filepath.EvalSymlinks(proj); err != nil {
		t.Fatal(err)
	} else if p := trackerAbove(real); p != "" { // before any bd command: bd looks upwards and would use that one
		t.Skipf("the temp folder is below a tracker (%s): set TMPDIR elsewhere", p)
	}
	env := []string{"ABACUS_TEST_AS_MAIN=1", "HOME=" + home, "USER=abacus-test", "BEADS_ACTOR=abacus-test",
		"XDG_STATE_HOME=" + home + "/s", "XDG_CONFIG_HOME=" + home + "/c", "XDG_DATA_HOME=" + home + "/d",
		"PATH=" + filepath.Dir(bd) + ":" + filepath.Dir(git) + ":/usr/bin:/bin"}
	for _, c := range [][]string{{git, "init", "-q", "."}, {bd, "init", "--non-interactive", "--prefix", "tt", "--quiet"}} {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Dir, cmd.Env = proj, env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("cannot set up an isolated tracker (%v): %s", err, out)
		}
	}
	cmd := exec.Command(os.Args[0], "serve", "--stdio", "--tracker", proj)
	cmd.Dir, cmd.Env = home, env
	in, _ := cmd.StdinPipe()
	outR, _ := cmd.StdoutPipe()
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	rd := bufio.NewReaderSize(outR, 1<<20)
	n := 0
	call := func(method, params string) json.RawMessage {
		t.Helper()
		n++
		line := `{"jsonrpc":"2.0","id":` + strconv.Itoa(n) + `,"method":"` + method + `","params":` + params + `}` + "\n"
		if _, err := in.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
		l, err := rd.ReadString('\n')
		if err != nil {
			t.Fatalf("%s: %v (stderr: %s)", method, err, &stderr)
		}
		var m struct {
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal([]byte(l), &m); err != nil || m.Error != nil {
			t.Fatalf("%s: %s (stderr: %s)", method, l, &stderr)
		}
		return m.Result
	}
	write := func(method, params string) string {
		t.Helper()
		var plan struct {
			PlanID string `json:"plan_id"`
		}
		if err := json.Unmarshal(call(method, params), &plan); err != nil || plan.PlanID == "" {
			t.Fatalf("%s: no plan (%v)", method, err)
		}
		var res struct {
			Task struct {
				ID string `json:"id"`
			} `json:"task"`
			ID string `json:"id"`
		}
		if err := json.Unmarshal(call("apply", `{"plan_id":"`+plan.PlanID+`"}`), &res); err != nil {
			t.Fatal(err)
		}
		if res.Task.ID != "" {
			return res.Task.ID
		}
		return res.ID
	}
	listed := func() string { return string(call("tasks.list", `{}`)) }

	call("initialize", `{"protocol_version":1,"client":{"name":"Abacus","version":"test"}}`)
	id := write("plan.task.create", `{"title":"serve e2e task","priority":2}`)
	if id == "" || !strings.Contains(listed(), "serve e2e task") {
		t.Fatalf("created task %q not read back: %s", id, listed())
	}
	write("plan.task.update", `{"id":"`+id+`","title":"serve e2e renamed","status":"in_progress"}`)
	if l := listed(); !strings.Contains(l, "serve e2e renamed") || !strings.Contains(l, "in_progress") {
		t.Fatalf("update not read back: %s", l)
	}
	write("plan.task.close", `{"id":"`+id+`","reason":"done"}`)
	if !strings.Contains(string(call("tasks.show", `{"id":"`+id+`"}`)), `"closed"`) {
		t.Fatal("close not read back")
	}

	raw, err := os.ReadFile(filepath.Join(home, "s", "abacus", "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 6 {
		t.Fatalf("audit lines = %d, want 6 (attempt and result per write):\n%s", len(lines), raw)
	}
	for _, l := range lines {
		var e struct {
			Via string `json:"via"`
		}
		if json.Unmarshal([]byte(l), &e) != nil || e.Via != "mac" {
			t.Errorf("audit line without via=mac: %s", l)
		}
	}
}
