package main

import (
	"strings"
	"testing"
	"time"
)

// The cockpit's mouse support in a real pseudo-terminal: the built `abacus tui --demo` receives real SGR
// mouse reports (the bytes a terminal sends). See tui_pty_harness_test.go.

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
	t.Parallel()
	p := newPane(t, 120, 36, plainEnv, "")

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
	lines = p.until("the flat list", has("[Tasks]"), lacks("+-- "))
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
