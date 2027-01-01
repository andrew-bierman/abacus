package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// What only a real terminal shows: the bytes the renderer really writes, resizes, bracketed paste, key
// floods, and the state the terminal is left in. What each screen says is pinned by the goldens in
// internal/tui; here one or two words per screen are enough. The harness is tui_pty_harness_test.go.

// tabMarks are words each tab shows once its demo data has been read.
var tabMarks = [][]string{
	{"[Board]", "Recent threads", "#15 in dev/web"},
	{"[Tasks]", "> ac-01", "Fleet workspace", "12 of 14"},
	{"[Leases]", "dm-zoj (held)", "holder"},
	{"[Queues]", "Needs attention 1", "T-1 (running)"},
	{"[Agents]", "codex-demo-1", "Claude Code"},
	{"[Factory]", "Live Lanes", "Moving Cards"},
}

// plain checks the bytes of the pane, attributes included: ASCII only, and no color.
func (p *pane) plain() {
	p.t.Helper()
	raw := p.tmux("capture-pane", "-p", "-e", "-t", "ab")
	for _, l := range strings.Split(raw, "\n") {
		for _, r := range l {
			if r > 0x7e {
				p.t.Fatalf("%q in the ASCII mode: %q", r, l)
			}
		}
	}
	if m := colorSGR.FindString(raw); m != "" {
		p.t.Fatalf("color %q under NO_COLOR:\n%q", m, raw)
	}
}

// colorSGR is an escape that sets a foreground or background color.
var colorSGR = regexp.MustCompile("\x1b\\[([0-9;]*;)?([34][0-8]|9[0-7]|10[0-7])[;m]")

func TestTUITabsAndViewsInARealTerminal(t *testing.T) {
	t.Parallel()
	p := newPane(t, 120, 36, plainEnv, "")
	first := make([][]string, len(tabMarks))
	for i, marks := range tabMarks {
		if i > 0 { // it opens on Board
			p.keys(fmt.Sprint(i + 1))
		}
		first[i] = p.until("tab "+marks[0], has(marks...), p.framed)
		p.plain()
	}
	// A second round with tab: each repaint over another tab leaves exactly the first picture.
	for i := range tabMarks {
		p.keys("Tab")
		p.until("back on "+tabMarks[i][0], p.framed, same(first[i]))
	}
	p.keys("BTab")
	p.until("shift+tab", same(first[len(tabMarks)-2]))

	p.keys("2")
	list := p.until("Tasks", same(first[1]))
	for _, v := range [][]string{
		{"[Kanban]", "> Open 6", "Deferred 1", "> ac-01"},
		{"[Graph]", "focus ac-01", "- Chain -"},
		{"[Insights]", "Next picks", "> ac-12"},
	} {
		p.keys("v")
		p.until("view "+v[0], has(v...), p.framed)
		p.plain()
	}
	p.keys("v")
	p.until("back on the list", p.framed, same(list))
}

// With no tab named it opens on the home screen; v goes to the tabs and 0 comes back.
func TestTUIHomeInARealTerminal(t *testing.T) {
	t.Parallel()
	p := newPane(t, 120, 36, plainEnv, builtAbacus(t)+" tui --demo")
	p.until("home", has("Needs you", "Working now", "Done today", "other views"))
	p.keys("v")
	p.until("the tabs", has("[Board]", "0 home"), p.framed)
	p.keys("0")
	p.until("home again", has("Needs you", "other views"))
}

func TestTUIUnicodeAndColorInARealTerminal(t *testing.T) {
	t.Parallel()
	p := newPane(t, 120, 36, "LANG=C.UTF-8", "")
	for i, marks := range tabMarks[:3] {
		p.keys(fmt.Sprint(i + 1))
		p.until("tab "+marks[0], p.framed, has("╭─ ▸ ", "╰─", "│"), func(lines []string) error {
			// The active tab is marked by color here, not by brackets: look for the other words.
			return has(marks[len(marks)-1])(lines)
		})
		if raw := p.tmux("capture-pane", "-p", "-e", "-t", "ab"); !colorSGR.MatchString(raw) {
			t.Fatalf("no color on:\n%q", raw)
		}
	}
}

func TestTUIResizeInARealTerminal(t *testing.T) {
	t.Parallel()
	p := newPane(t, 120, 36, plainEnv, "")
	p.waitFor("[Board]")
	p.keys("2")
	p.until("Tasks", selected("ac-01"))
	p.keys("-N", "7", "Down")
	wide := p.until("a task in the middle", p.framed, selected("ac-25"), has("+- ac-25 -"))

	fits := func(w, h int) {
		t.Helper()
		p.resize(w, h)
		p.until(fmt.Sprintf("%dx%d", w, h), p.framed, selected("ac-25"), lacks("too small"))
	}
	small := func(w, h int) {
		t.Helper()
		p.resize(w, h)
		p.until(fmt.Sprintf("%dx%d", w, h), has(fmt.Sprintf("needs 40x12, has %dx%d", w, h)), func(lines []string) error {
			if len(lines) != h+1 || !strings.Contains(lines[h-1], "? help") {
				return errors.New("the footer is not on the last row")
			}
			for i, l := range lines[3 : h-1] {
				if l != "" {
					return fmt.Errorf("row %d has a leftover: %q", i+3, l)
				}
			}
			return nil
		})
	}
	fits(100, 30) // the narrowest with the detail beside the list
	fits(99, 30)
	fits(60, 40) // narrower and taller at once
	fits(40, 12) // the minimum
	small(30, 8)
	small(120, 11) // wide enough, one row short
	fits(40, 12)
	fits(200, 50)
	p.resize(120, 36)
	p.until("back at the first size", p.framed, same(wide))

	// A dragged corner: many sizes with no pause between them.
	for _, s := range [][2]int{{110, 33}, {90, 28}, {70, 20}, {45, 14}, {30, 8}, {50, 40}, {130, 20}, {119, 35}} {
		p.resize(s[0], s[1])
	}
	p.resize(120, 36)
	p.until("after a burst of resizes", p.framed, same(wide))

	// Board: the thread is beside the list when wide, and takes its place after enter when stacked.
	p.keys("1")
	board := p.until("Board", has(tabMarks[0]...), has("+- Thread -"), p.framed)
	p.resize(80, 30)
	p.until("Board stacked", p.framed, has("Recent threads"), lacks("Thread -"))
	p.keys("Enter")
	p.until("the thread alone", p.framed, has("2 replies, latest:"), lacks("Recent threads"))
	p.keys("Escape")
	p.until("Board stacked again", p.framed, has("Recent threads"))
	p.resize(120, 36)
	p.until("Board wide again", same(board))
}

func TestTUIListFilterAndPasteInARealTerminal(t *testing.T) {
	t.Parallel()
	p := newPane(t, 99, 30, plainEnv, "") // one panel at a time, so drilling in repaints everything
	p.waitFor("[Board]")
	p.keys("2")
	p.until("Tasks", p.framed, selected("ac-01"))
	p.keys("j")
	p.until("j", selected("ac-12"))
	p.keys("Down")
	p.until("down", selected("ac-15"))
	p.keys("k")
	list := p.until("k", p.framed, selected("ac-12"))

	p.keys("Enter")
	p.until("the detail", p.framed, has("+- > ac-12 -", "Blocked by"), lacks("ac-36"))
	p.keys("Escape")
	p.until("back from the detail", p.framed, same(list))

	p.keys("/")
	p.typed("reader")
	p.until("one match", p.framed, has("/reader|", "1 of 14"), selected("ac-21"))
	p.typed("zz")
	p.until("no match", p.framed, has("/readerzz|", "0 of 14", "No tasks match this filter"), lacks("ac-"))
	p.keys("Escape")
	p.until("filter cleared", p.framed, has("/ to filter", "12 of 14"), lacks("readerzz"))
	p.keys("-N", "20", "Up")
	p.until("the first task", selected("ac-01"))
	p.keys("Down")
	p.until("the whole list again", p.framed, same(list))

	// A bracketed paste is text: its newlines do not press enter and its q does not quit.
	p.keys("/")
	p.waitFor("enter keep")
	p.tmux("set-buffer", "-b", "clip", "ac-12\nj q\n2nd")
	p.tmux("paste-buffer", "-p", "-b", "clip", "-t", "ab")
	p.until("a pasted query", p.framed, has("/ac-12 j q 2nd|", "0 of 14", "enter keep"))
	p.keys("Escape")
	p.until("paste cleared", p.framed, same(list))

	// Wide characters: the caret and the right-hand text stay in place, and backspace takes whole ones.
	p.keys("/")
	p.waitFor("enter keep")
	p.typed("日本🚀é")
	p.until("a wide query", p.framed, has("/日本🚀é|", "0 of 14"), func(lines []string) error {
		if n := len(cells(lines[3])); n != p.w {
			return fmt.Errorf("the filter row is %d cells wide, want %d", n, p.w)
		}
		return nil
	})
	p.keys("BSpace", "BSpace", "BSpace")
	p.until("three taken back", has("/日|"), lacks("本", "🚀", "é"))
	p.keys("Escape")
	p.until("wide query cleared", p.framed, same(list))
}

func TestTUIOverlaysInARealTerminal(t *testing.T) {
	t.Parallel()
	p := newPane(t, 120, 36, plainEnv, "")
	p.waitFor("[Board]")
	p.keys("2")
	under := p.until("Tasks", has(tabMarks[1]...), p.framed)

	// Each one covers the tab and, closed, leaves nothing behind.
	for _, o := range []struct {
		key   string
		marks []string
	}{
		{"?", []string{"Tasks Tree keys", "?/esc close"}},
		{",", []string{"> Settings - Interface", "[x] Tab Board", "esc close"}},
		{"D", []string{"> Settings - Doctor", "Demo mode", "esc close"}},
		{"C-k", []string{"> Search -", "enter jump", "esc close"}},
	} {
		p.keys(o.key)
		p.until("overlay "+o.key, has(o.marks...), lacks("ac-36", "? help"))
		p.keys("Escape")
		p.until("closed "+o.key, p.framed, same(under))
	}
	p.keys(":")
	p.waitFor("enter go")
	p.keys("Escape")
	p.until("closed :", p.framed, same(under))

	p.keys(":")
	p.waitFor("enter go")
	p.typed("leases")
	p.until("the prompt", has(":leases|"))
	p.keys("Enter")
	p.until("the prompt's jump", p.framed, has(tabMarks[2]...))

	p.keys("C-k")
	p.waitFor("enter jump")
	p.typed("ac-33")
	p.until("a search hit", has("search ac-33|", "> ac-33"))
	p.keys("Enter")
	p.until("the search's jump", p.framed, has("[Tasks]"), selected("ac-33"))
}

func TestTUICancelledWriteInARealTerminal(t *testing.T) {
	t.Parallel()
	p := newPane(t, 120, 36, plainEnv, "")
	p.waitFor("[Board]")
	p.keys("2")
	p.until("Tasks", has(tabMarks[1]...), p.framed)
	p.keys("Down")
	before := p.until("a task", selected("ac-12"), has("+- ac-12 -"))
	rows := func(lines []string) string {
		var out []string
		for _, l := range lines {
			if strings.Contains(l, "  ac-") || strings.Contains(l, "> ac-") {
				out = append(out, l)
			}
		}
		return settled(out)
	}
	for _, cancel := range []string{"n", "Escape"} {
		p.keys("x")
		p.until("the confirm screen", has("Confirm this change", "close task ac-12", "bd close ac-12 --json", "y apply"), lacks("? help"))
		p.keys(cancel)
		p.until("cancelled with "+cancel, has("cancelled: nothing was changed"), lacks("Confirm this change", "closed demo"), selected("ac-12"),
			func(lines []string) error {
				if rows(lines) != rows(before) {
					return errors.New("the task rows changed")
				}
				return nil
			})
	}
	p.keys("q")
	p.ended()
	err := filepath.WalkDir(p.home, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			t.Errorf("a demo session with no confirmed write left %s", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestTUIKeyFloodInARealTerminal(t *testing.T) {
	t.Parallel()
	p := newPane(t, 120, 36, plainEnv, "")
	p.waitFor("[Board]")
	p.keys("2")
	p.until("Tasks", selected("ac-01"))
	p.keys("-N", "20", "Up")
	top := p.until("the first task", p.framed, selected("ac-01"), has("+- ac-01 -"))

	p.keys("-N", "400", "Down")
	p.until("400 down", p.framed, selected("ac-36"), has("+- ac-36 -"))
	p.keys("-N", "400", "Up")
	p.until("400 up", p.framed, same(top))
	// Letters this fast reach the program several to a message; each still counts as one press.
	p.keys("-N", "5", "Down")
	fifth := p.until("5 down", p.framed, selected("ac-20"))
	p.keys("-N", "5", "Up")
	p.until("5 up", same(top))
	p.typed("jjjjj")
	p.until("jjjjj is five rows down", p.framed, same(fifth))
	p.typed("kkkkk")
	p.until("kkkkk is five rows up", p.framed, same(top))
	p.typed(strings.Repeat("j", 200) + strings.Repeat("jk", 100) + strings.Repeat("k", 200))
	p.until("after 600 letters", p.framed, same(top))
	p.keys("j")
	p.until("one more j", p.framed, selected("ac-12"), has("+- ac-12 -"))
}

// A y that arrives in the same read as the key that asks is not an answer; pressed at the question, it is.
func TestTUITypedAheadYDoesNotConfirmInARealTerminal(t *testing.T) {
	t.Parallel()
	p := newPane(t, 120, 36, plainEnv, "")
	p.waitFor("[Board]")
	p.keys("2")
	p.until("Tasks", has(tabMarks[1]...), p.framed)
	p.keys("n")
	p.until("the form", has("New task", "> Title"))
	p.typed("hello")
	p.keys("Enter")
	p.until("the second field", has("> Description"))
	p.keys("Enter")
	p.until("the last field", has("> Priority"))
	p.typed("\ry") // the return reviews the task and asks; the y was typed before anybody saw that
	sent := time.Now()
	p.until("the question still waits", has("Confirm this change", "y apply"), func([]string) error {
		if time.Since(sent) < time.Second { // as long as a person needs at the least
			return errors.New("not read yet")
		}
		return nil
	})
	p.keys("y")
	p.until("applied", lacks("Confirm this change"), has("[Tasks]", "demo change"))
}

func TestTUIExitRestoresTheTerminal(t *testing.T) {
	t.Parallel()
	p := newPane(t, 100, 30, plainEnv+" PS1='$ '", "sh")
	bin := builtAbacus(t)
	pidFile := filepath.Join(p.home, "pid")
	// The modes the program turns on, as the terminal has them: alternate screen, mouse (any and SGR),
	// bracketed paste, visible cursor.
	modes := func() string {
		got := strings.TrimSpace(p.tmux("display-message", "-p", "-t", "ab",
			"#{alternate_on} #{mouse_any_flag} #{mouse_sgr_flag} #{bracket_paste_flag} #{cursor_flag}"))
		return strings.Replace(got, "  ", " - ", 1) // tmux before 3.7 has no bracketed paste flag to show
	}
	isModes := func(want string) check {
		return func([]string) error {
			got := modes()
			if strings.Contains(got, " - ") {
				want = regexp.MustCompile(`^(\d \d \d) \d `).ReplaceAllString(want, "$1 - ")
			}
			if got != want {
				return fmt.Errorf("alternate screen, mouse, SGR mouse, paste, cursor = %s, want %s", got, want)
			}
			return nil
		}
	}
	// A shell may turn bracketed paste on for its own prompt: what counts is that its state comes back.
	p.waitFor("$")
	shell := modes()
	if !strings.HasPrefix(shell, "0 0 0 ") || !strings.HasSuffix(shell, " 1") {
		t.Fatalf("the shell starts with modes %s", shell)
	}
	for i, end := range []struct {
		name string
		do   func()
	}{
		{"q", func() { p.keys("q") }},
		{"ctrl+c", func() { p.keys("C-c") }},
		{"SIGTERM", func() {
			pid, err := os.ReadFile(pidFile)
			if err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command("kill", "-TERM", strings.TrimSpace(string(pid))).CombinedOutput(); err != nil {
				t.Fatalf("kill: %v %s", err, out)
			}
		}},
	} {
		p.typed(fmt.Sprintf(`clear; echo before""-%d; sh -c 'echo $$ >%s; exec %s tui --demo --tab board'; echo status""-%d=$?`, i, pidFile, bin, i))
		p.keys("Enter")
		p.until("running, before "+end.name, p.framed, has("[Board]"), lacks("before-"), isModes("1 1 1 1 0"))
		end.do()
		// Zero for all three: a quit was asked for, and SIGTERM ends the program as q does.
		p.until("after "+end.name, has(fmt.Sprintf("before-%d", i), fmt.Sprintf("status-%d=0", i)), lacks("[Board]", "? help"), isModes(shell))
		p.typed(fmt.Sprintf(`echo usable""-%d`, i)) // echoed by the terminal, then run by the shell
		p.keys("Enter")
		p.until("the shell after "+end.name, has(fmt.Sprintf(`echo usable""-%d`, i), fmt.Sprintf("usable-%d", i)))
	}
}
