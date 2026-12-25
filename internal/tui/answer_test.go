package tui

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// Whatever the screen: when its footer offers "y apply" a y pressed at once does nothing, and the same y applies
// after a pause. On every other screen the wait is off. The scenarios are the goldens', so a new confirm screen
// that has a golden is covered.
func TestNoConfirmScreenTakesAYTypedAhead(t *testing.T) {
	asked := 0
	for _, sc := range scenarios() {
		m := sc.build(t, asciiTheme())
		m = sized(m, 140, 40)
		for _, k := range sc.keys {
			m = press(m, k)
		}
		mm, ok := m.(*Model)
		if !ok {
			continue
		}
		foot := lines(m)[len(lines(m))-1]
		if offers := strings.Contains(foot, "y apply") || strings.Contains(foot, "y post"); offers != mm.asksYes() {
			t.Errorf("%s: asksYes is %v under the footer %q", sc.name, mm.asksYes(), foot)
			continue
		}
		if !mm.asksYes() {
			continue
		}
		asked++
		mm.answerAfter = time.Hour
		before := m.View()
		if _, cmd := m.Update(keyS("y")); cmd != nil || m.View() != before {
			t.Errorf("%s: a y typed ahead was taken as the answer", sc.name)
		}
		mm.quiet = time.Now().Add(-2 * time.Hour)
		if m.Update(keyS("y")); m.View() == before {
			t.Errorf("%s: a y after the pause does nothing", sc.name)
		}
	}
	if asked < 10 {
		t.Fatalf("only %d confirm screens were tried", asked)
	}
}

// A space and a y read together are two messages: the space stages the change, the y must not apply it.
func TestAYReadWithTheKeyThatAsksDoesNotAnswer(t *testing.T) {
	m, st, _, au := settingsModel(t, false)
	m = keys(m, ",", "down", "down")
	mm := m.(*Model)
	mm.answerAfter = time.Hour
	m = keys(m, " ", "y")
	if _, err := os.Stat(st.Path); err == nil || au.n != 0 || mm.settings.staged == nil {
		t.Fatal("the change was applied before anybody could read the question")
	}
	mm.quiet = time.Now().Add(-2 * time.Hour)
	press(m, "y")
	if _, err := os.Stat(st.Path); err != nil {
		t.Fatal("y on a question that has been on screen must apply it")
	}
}

// A tab hidden and shown again starts its reads past the last section's, so that one's late answer is not its own.
func TestARebuiltTabIgnoresTheLastSectionsRead(t *testing.T) {
	read := func(context.Context) leasesRead { return leasesRead{} }
	old, fresh := newLeasesSection(read), newLeasesSection(read)
	late := old.fetch()
	fresh.setGen(1 << 20)
	fresh.fetch()
	if fresh.Update(late()); !fresh.busy || fresh.loaded {
		t.Fatal("the new section took the old one's answer for its own")
	}
}
