package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// The harness of the pseudo-terminal tests (tui_pty_*_test.go): the built binary runs inside a tmux pane
// on a private socket, gets the bytes a terminal sends, and the test reads the screen back. It reads and
// writes nothing of the machine: demo data, an empty HOME, a private socket, and "/" as the working
// directory (a temp directory can sit under a real home, where an ancestor may hold a real tracker).

const (
	plainEnv = "NO_COLOR=1 ABACUS_ASCII=1"
	ptyWait  = 20 * time.Second // the machine may be busy; a passing check never waits this long
	ptyPoll  = 40 * time.Millisecond
)

// The binary is built once per test process; TestMain removes it.
var ptyBin struct {
	once sync.Once
	dir  string
	err  error
}

func builtAbacus(t *testing.T) string {
	t.Helper()
	ptyBin.once.Do(func() {
		if ptyBin.dir, ptyBin.err = os.MkdirTemp("", "abbin"); ptyBin.err != nil {
			return
		}
		if out, err := exec.Command("go", "build", "-o", filepath.Join(ptyBin.dir, "abacus"), ".").CombinedOutput(); err != nil {
			ptyBin.err = fmt.Errorf("go build: %w\n%s", err, out)
		}
	})
	if ptyBin.err != nil {
		t.Fatal(ptyBin.err)
	}
	return filepath.Join(ptyBin.dir, "abacus")
}

func removeBuiltAbacus() {
	if ptyBin.dir != "" {
		os.RemoveAll(ptyBin.dir)
	}
}

type pane struct {
	t      *testing.T
	socket string
	home   string
	env    []string
	w, h   int
}

// newPane runs command (the cockpit on demo data when empty) in a w by h pane. env is extra NAME=value
// words for it. Skipped when tmux is not installed or with -short.
func newPane(t *testing.T, w, h int, env, command string) *pane {
	t.Helper()
	if testing.Short() {
		t.Skip("-short")
	}
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	bin := builtAbacus(t)
	dir, err := os.MkdirTemp("", "abpty") // short: a unix socket path has a length limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	p := &pane{t: t, socket: filepath.Join(dir, "s"), home: home, w: w, h: h, env: []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + home, "TERM=xterm-256color",
	}}
	if command == "" {
		command = bin + " tui --demo --tab board"
	}
	app := fmt.Sprintf("env -i HOME=%s XDG_STATE_HOME=%s/s XDG_CONFIG_HOME=%s/c XDG_DATA_HOME=%s/d TMPDIR=%s PATH=/usr/bin:/bin TERM=xterm-256color ABACUS_UPDATE_CHECK=0 %s %s",
		home, home, home, home, dir, env, command)
	t.Cleanup(func() { p.run("kill-server") }) // before new-session: that can fail with the server already up
	p.tmux("new-session", "-d", "-s", "ab", "-c", "/", "-x", fmt.Sprint(w), "-y", fmt.Sprint(h), app)
	// Cleanups do not run when the test process is killed or times out: the server then ends itself.
	p.tmux("run-shell", "-b", fmt.Sprintf("while kill -0 %d 2>/dev/null; do sleep 2; done; tmux -S %s kill-server", os.Getpid(), p.socket))
	return p
}

// run is one tmux command on the private socket (-u: the test reads UTF-8 whatever its own locale is).
func (p *pane) run(args ...string) (string, error) {
	cmd := exec.Command("tmux", append([]string{"-u", "-S", p.socket, "-f", "/dev/null"}, args...)...)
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

// keys sends keys by tmux name ("j", "Enter", "C-k"). Wait for what Escape does before sending more: a
// key right behind it reads as alt+key, as in any terminal.
func (p *pane) keys(names ...string) {
	p.t.Helper()
	p.tmux(append([]string{"send-keys", "-t", "ab"}, names...)...)
}

func (p *pane) typed(text string) {
	p.t.Helper()
	p.tmux("send-keys", "-t", "ab", "-l", text)
}

func (p *pane) resize(w, h int) {
	p.t.Helper()
	p.w, p.h = w, h
	p.tmux("resize-window", "-t", "ab", "-x", fmt.Sprint(w), "-y", fmt.Sprint(h))
}

// check is one condition on the screen; its error says what is wrong.
type check func(lines []string) error

// until polls the screen until every check passes on two reads in a row that show the same thing, so a
// half-painted frame neither passes nor fails. It returns that screen.
func (p *pane) until(what string, checks ...check) []string {
	p.t.Helper()
	var lines []string
	var err error
	prev := ""
	for end := time.Now().Add(ptyWait); time.Now().Before(end); time.Sleep(ptyPoll) {
		lines = p.screen()
		err = nil
		for _, c := range checks {
			if err = c(lines); err != nil {
				break
			}
		}
		if err != nil {
			prev = ""
			continue
		}
		now := settled(lines)
		if now == prev {
			return lines
		}
		prev, err = now, errors.New("the screen never settled")
	}
	p.t.Fatalf("%s: %v\n%s", what, err, strings.Join(lines, "\n"))
	return nil
}

// waitFor polls the screen until it holds want.
func (p *pane) waitFor(want string) []string {
	p.t.Helper()
	return p.until("waiting for "+want, has(want))
}

func has(wants ...string) check {
	return func(lines []string) error {
		all := strings.Join(lines, "\n")
		for _, w := range wants {
			if !strings.Contains(all, w) {
				return fmt.Errorf("never saw %q", w)
			}
		}
		return nil
	}
}

func lacks(bad ...string) check {
	return func(lines []string) error {
		all := strings.Join(lines, "\n")
		for _, b := range bad {
			if strings.Contains(all, b) {
				return fmt.Errorf("%q is on the screen", b)
			}
		}
		return nil
	}
}

// same is the check that the screen shows what it showed before, clocks aside.
func same(before []string) check {
	return func(lines []string) error {
		if a, b := settled(before), settled(lines); a != b {
			return fmt.Errorf("the screen differs from before, which was:\n%s\nand is now:", strings.Join(before, "\n"))
		}
		return nil
	}
}

var (
	changedMark = regexp.MustCompile(` [,·] [*●] \d+ changed( just now| \d+s ago)?`)
	clock       = regexp.MustCompile(`\b\d+[smhd]\b`)
	runOf       = regexp.MustCompile(`  +|--+|──+`)
)

// settled is the screen without what moves on its own: ages and the "changed" mark of the demo tracker,
// and the padding that makes room for them.
func settled(lines []string) string {
	s := changedMark.ReplaceAllString(strings.Join(lines, "\n"), "")
	s = clock.ReplaceAllString(s, "T")
	return runOf.ReplaceAllStringFunc(s, func(r string) string { return string([]rune(r)[:1]) })
}

// boxes folds the drawn borders and the cursor glyph to their ASCII forms, cell for cell.
var boxes = strings.NewReplacer("╭", "+", "╮", "+", "╰", "+", "╯", "+", "─", "-", "│", "|", "▸", ">")

// cells is a line by terminal column: a wide character takes two.
func cells(line string) []rune {
	var out []rune
	for _, r := range boxes.Replace(line) {
		out = append(out, r)
		if ansi.StringWidth(string(r)) == 2 {
			out = append(out, 0)
		}
	}
	return out
}

// framed checks that the frame fills the pane and nothing is left over or torn: one header, the footer on
// the last row only, and panels whose borders line up from their top edge to the row above the footer.
func (p *pane) framed(lines []string) error {
	if len(lines) != p.h+1 || lines[p.h] != "" { // capture-pane ends the last row with a newline
		return fmt.Errorf("%d rows, want %d", len(lines)-1, p.h)
	}
	for i, l := range lines[:p.h] {
		if (i == p.h-1) != (strings.Contains(l, "? help") || strings.Contains(l, "ctrl+c quit")) {
			return fmt.Errorf("row %d: the footer must be on the last row, and only there", i)
		}
		isTabRow := (strings.Contains(l, "Leases") && strings.Contains(l, "Queues")) || strings.Contains(l, "/6")
		if (i == 0) != isTabRow {
			return fmt.Errorf("row %d: the tabs must be on the first row, and only there", i)
		}
	}
	var edges []int // the columns of the open panels' borders, nil between panels
	seen := false
	for i, l := range lines[:p.h-1] {
		c := cells(l)
		border := len(c) > 1 && c[0] == '+' && c[1] == '-'
		if !border && !seen {
			continue // the rows above the panels
		}
		seen = true
		if len(c) != p.w {
			return fmt.Errorf("row %d is %d cells wide, want %d", i, len(c), p.w)
		}
		switch {
		case border:
			var at []int
			for x, r := range c {
				if r == '+' {
					at = append(at, x)
				}
			}
			if edges == nil {
				edges = at
				continue
			}
			if !slices.Equal(at, edges) {
				return fmt.Errorf("row %d closes borders at %v, opened at %v", i, at, edges)
			}
			edges = nil
		case edges == nil:
			return fmt.Errorf("row %d is outside any panel", i)
		default:
			for _, x := range edges {
				if c[x] != '|' {
					return fmt.Errorf("row %d: no border at column %d", i, x)
				}
			}
		}
	}
	if !seen || edges != nil {
		return errors.New("no whole panel down to the footer")
	}
	return nil
}

var taskCursor = regexp.MustCompile(`^\| > (ac-\d+) `)

// selected checks that the Tasks list has exactly one cursor, on id.
func selected(id string) check {
	return func(lines []string) error {
		var got []string
		for _, l := range lines {
			if m := taskCursor.FindStringSubmatch(boxes.Replace(l)); m != nil {
				got = append(got, m[1])
			}
		}
		if len(got) != 1 || got[0] != id {
			return fmt.Errorf("selected %v, want %s", got, id)
		}
		return nil
	}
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

// ended waits for the program to exit, which ends its session.
func (p *pane) ended() {
	p.t.Helper()
	for end := time.Now().Add(ptyWait); time.Now().Before(end); time.Sleep(ptyPoll) {
		if _, err := p.run("has-session", "-t", "ab"); err != nil {
			return
		}
	}
	p.t.Fatal("the program did not end")
}
