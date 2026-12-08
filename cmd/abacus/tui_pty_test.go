package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A real pseudo-terminal test of the cockpit's mouse support: the built `abacus tui --demo` runs inside a
// tmux pane on a private socket and receives real SGR mouse reports (the bytes a terminal sends), and the
// test reads the screen back. It reads and writes nothing of the machine: demo data, an empty HOME, a
// private tmux directory. Skipped when tmux is not installed or with -short.

type pane struct {
	t      *testing.T
	socket string
	env    []string
}

// run is one tmux command on the private socket.
func (p *pane) run(args ...string) (string, error) {
	cmd := exec.Command("tmux", append([]string{"-L", p.socket, "-f", "/dev/null"}, args...)...)
	cmd.Env = p.env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (p *pane) tmux(args ...string) string {
	p.t.Helper()
	out, err := p.run(args...)
	if err != nil {
		p.t.Fatalf("tmux %v: %v\n%s", args, err, out)
	}
	return out
}

func (p *pane) screen() []string {
	return strings.Split(p.tmux("capture-pane", "-p", "-t", "ab"), "\n")
}

// waitFor polls the screen until it holds want.
func (p *pane) waitFor(want string) []string {
	p.t.Helper()
	var lines []string
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		lines = p.screen()
		if strings.Contains(strings.Join(lines, "\n"), want) {
			return lines
		}
	}
	p.t.Fatalf("never saw %q on:\n%s", want, strings.Join(lines, "\n"))
	return nil
}

// mouse sends one SGR report (1-based cell, as terminals count): a press, then the release.
func (p *pane) mouse(button, x, y int) {
	p.t.Helper()
	for _, end := range []string{"M", "m"} {
		if button >= 64 && end == "m" {
			break // the wheel has no release
		}
		seq := fmt.Sprintf("\x1b[<%d;%d;%d%s", button, x, y, end)
		args := []string{"send-keys", "-t", "ab", "-H"}
		for _, b := range []byte(seq) {
			args = append(args, fmt.Sprintf("%02x", b))
		}
		p.tmux(args...)
	}
}

// col is the 0-based column of word in line.
func col(line, word string) int { return strings.Index(line, word) }

// selectedRow is the index of the screen line holding the list cursor ("> " in the ASCII theme), -1 if none.
func selectedRow(lines []string) int {
	for i, l := range lines {
		if strings.Contains(l, "> ") && !strings.Contains(l, "+-") && i > 1 {
			return i
		}
	}
	return -1
}

func TestTUIMouseInARealTerminal(t *testing.T) {
	if testing.Short() {
		t.Skip("-short")
	}
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	dir, err := os.MkdirTemp("", "abpty") // short: a unix socket path has a length limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	bin := filepath.Join(dir, "abacus")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	p := &pane{t: t, socket: fmt.Sprintf("abpty%d", os.Getpid()), env: []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + home, "TMUX_TMPDIR=" + dir, "TERM=xterm-256color",
	}}
	app := fmt.Sprintf("env -i HOME=%s XDG_STATE_HOME=%s/s XDG_CONFIG_HOME=%s/c XDG_DATA_HOME=%s/d TERM=xterm-256color NO_COLOR=1 ABACUS_ASCII=1 ABACUS_UPDATE_CHECK=0 %s tui --demo",
		home, home, home, home, bin)
	p.tmux("new-session", "-d", "-s", "ab", "-x", "120", "-y", "36", app)
	t.Cleanup(func() { p.run("kill-session", "-t", "ab") })

	// The cockpit starts on Board.
	lines := p.waitFor("[Board]")
	head := lines[0]

	// A click on a tab switches to it.
	p.mouse(0, col(head, "Leases")+2, 1)
	p.waitFor("[Leases]")
	p.mouse(0, col(head, "Tasks")+2, 1)
	lines = p.waitFor("[Tasks]")

	// Tasks: wait for the rows, move to the flat list so every row is one line.
	var sel int
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		lines = p.screen()
		if sel = selectedRow(lines); sel > 0 {
			break
		}
	}
	if sel < 0 {
		t.Fatalf("no selected task row:\n%s", strings.Join(lines, "\n"))
	}
	p.tmux("send-keys", "-t", "ab", "T")
	time.Sleep(300 * time.Millisecond)
	lines = p.screen()
	sel = selectedRow(lines)

	// The wheel moves the selection three rows; wheel up moves it back.
	p.mouse(65, 40, sel+4)
	var got int
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if got = selectedRow(p.screen()); got == sel+3 {
			break
		}
	}
	if got != sel+3 {
		t.Fatalf("wheel down: selection at line %d, want %d", got, sel+3)
	}
	p.mouse(64, 40, sel+4)
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if got = selectedRow(p.screen()); got == sel {
			break
		}
	}
	if got != sel {
		t.Fatalf("wheel up: selection at line %d, want %d", got, sel)
	}

	// A click on a row selects it.
	p.mouse(0, 40, sel+3) // 1-based row sel+3 is 0-based line sel+2
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if got = selectedRow(p.screen()); got == sel+2 {
			break
		}
	}
	if got != sel+2 {
		t.Fatalf("click on a row: selection at line %d, want %d", got, sel+2)
	}

	// A click on a column heading sorts by it.
	lines = p.screen()
	hy := -1
	for i, l := range lines {
		if strings.Contains(l, " title") && strings.Contains(l, " age") {
			hy = i
			break
		}
	}
	if hy < 0 {
		t.Fatalf("no column headings on:\n%s", strings.Join(lines, "\n"))
	}
	p.mouse(0, col(lines[hy], "title")+2, hy+1)
	p.waitFor("sort: title")

	// q quits.
	p.tmux("send-keys", "-t", "ab", "q")
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if _, err := p.run("has-session", "-t", "ab"); err != nil {
			return
		}
	}
	t.Fatal("q did not end the program")
}
