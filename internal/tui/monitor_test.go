package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/andrew-bierman/abacus/internal/core"
)

// monitorNow is the injected clock of every monitor test and golden.
var monitorNow = goldenNow

func monitorFrameAt(r core.AgentsReport, w, h, sel int, cpu []float64) string {
	return monitorView{th: asciiTheme(), theme: "mono", rep: r, now: monitorNow, readAt: monitorNow, cpu: cpu, sel: sel, top: new(int), w: w, h: h}.render()
}

var monitorGoldenSizes = [][2]int{{40, 12}, {60, 24}, {80, 24}, {100, 30}, {140, 40}}

func TestMonitorGoldens(t *testing.T) {
	r := fixtureAgents()
	if r.Host == nil {
		t.Fatal("the demo report carries no host")
	}
	cpu := []float64{10, 20, 35, 80, 95, 40, 38}
	for _, sz := range monitorGoldenSizes {
		out := monitorFrameAt(r, sz[0], sz[1], 2, cpu)
		for i, l := range strings.Split(out, "\n") {
			if lipgloss.Width(l) > sz[0] {
				t.Errorf("%dx%d line %d is %d wide: %q", sz[0], sz[1], i, lipgloss.Width(l), l)
			}
		}
		if n := len(strings.Split(out, "\n")); n > sz[1] {
			t.Errorf("%dx%d frame has %d rows", sz[0], sz[1], n)
		}
		if strings.Contains(out, "\x1b") {
			t.Errorf("%dx%d: the mono theme emitted an escape", sz[0], sz[1])
		}
		checkGolden(t, fmt.Sprintf("monitor-%dx%d.ascii.golden", sz[0], sz[1]), out+"\n", true)
	}
}

func TestMonitorEveryStateFitsEverySize(t *testing.T) {
	reports := map[string]core.AgentsReport{
		"demo":    fixtureAgents(),
		"hostile": hostileAgents(),
		"empty":   {Header: core.Header{State: core.Connected}},
		"nohost":  {Header: core.Header{State: core.Connected}, Agents: fixtureAgents().Agents},
		"off":     {Header: core.Header{State: core.NotConnected, Reason: "x", HowToConnect: "y"}},
	}
	for name, r := range reports {
		for w := 1; w <= 150; w += 7 {
			for h := 1; h <= 45; h += 4 {
				out := monitorFrameAt(r, w, h, 0, nil)
				if strings.ContainsAny(out, "\x1b\x07\x00") {
					t.Fatalf("%s %dx%d leaked a control character: %q", name, w, h, out)
				}
				if tooSmall(w, h) {
					continue
				}
				lines := strings.Split(out, "\n")
				if len(lines) > h {
					t.Fatalf("%s %dx%d: %d rows", name, w, h, len(lines))
				}
				for _, l := range lines {
					if lipgloss.Width(l) > w {
						t.Fatalf("%s %dx%d: %q is wider", name, w, h, l)
					}
				}
			}
		}
	}
}

func TestMonitorHostPartsAreOptional(t *testing.T) {
	f, i := 50.0, int64(1<<30)
	tot := int64(2 << 30)
	r := core.AgentsReport{Header: core.Header{State: core.Connected}}
	for _, c := range []struct {
		h    *core.HostVitals
		want []string
		not  []string
	}{
		{nil, []string{"no host reading"}, []string{"CPU"}},
		{&core.HostVitals{CPUPercent: &f}, []string{"CPU", " 50%"}, []string{"MEM", "LOAD"}},
		{&core.HostVitals{MemUsed: &i, MemTotal: &tot}, []string{"MEM", "50%", "1G/2G"}, []string{"CPU"}},
		{&core.HostVitals{Load: []float64{1, 2.5, 3}}, []string{"LOAD 1.00 2.50 3.00"}, []string{"CPU"}},
	} {
		r.Host = c.h
		out := monitorFrameAt(r, 100, 30, 0, nil)
		for _, w := range c.want {
			if !strings.Contains(out, w) {
				t.Errorf("host %+v: missing %q in\n%s", c.h, w, out)
			}
		}
		for _, n := range c.not {
			if strings.Contains(out, n) {
				t.Errorf("host %+v: unexpected %q", c.h, n)
			}
		}
	}
}

func TestPercentSparkClampsAndIgnoresNaN(t *testing.T) {
	if got := percentSpark([]float64{-50, 0, 50, 100, 900, nan()}, 10); got != "▁▁▅██▁" {
		t.Fatalf("spark = %q", got)
	}
	if got := percentSpark([]float64{1, 2, 3, 100}, 2); len([]rune(got)) != 2 {
		t.Fatalf("spark is not cut to its width: %q", got)
	}
}

func nan() float64 { var z float64; return z / z }

func TestMonitorThemesWithoutColorEmitNoEscapes(t *testing.T) {
	s := monitorView{th: monitorTheme("mono"), theme: "mono", rep: fixtureAgents(), now: monitorNow, w: 100, h: 30, top: new(int)}.render()
	if strings.Contains(s, "\x1b") {
		t.Fatal("mono emitted an escape")
	}
}

func fedMonitor(reads *[]core.AgentsReport) *monitorModel {
	n := 0
	read := func(context.Context) core.AgentsReport {
		r := (*reads)[min(n, len(*reads)-1)]
		n++
		return r
	}
	clock := monitorNow
	m := newMonitorModel(read, time.Second, "mono", func() time.Time { return clock })
	return m
}

func monRun(m tea.Model, cmd tea.Cmd) tea.Model {
	if cmd == nil {
		return m
	}
	if msg, ok := cmd().(monitorMsg); ok {
		m, _ = m.Update(msg)
	}
	return m
}

func TestMonitorKeepsTheCursorOnTheSameAgentAcrossRefreshes(t *testing.T) {
	a := fixtureAgents()
	rev := a
	rev.Agents = append([]core.Agent(nil), a.Agents...)
	for i, j := 0, len(rev.Agents)-1; i < j; i, j = i+1, j-1 {
		rev.Agents[i], rev.Agents[j] = rev.Agents[j], rev.Agents[i]
	}
	reads := []core.AgentsReport{a, rev}
	m := fedMonitor(&reads)
	var mm tea.Model = m
	mm, _ = mm.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	mm = monRun(mm, m.Init())
	mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	want := m.rep.Agents[m.sel].ID
	mm = monRun(mm, m.fetch())
	if got := m.rep.Agents[m.sel].ID; got != want {
		t.Fatalf("cursor moved from %s to %s when the list was reordered", want, got)
	}
	_ = mm
}

func TestMonitorKeepsTheLastGoodFrameWhenARefreshIsUnusable(t *testing.T) {
	bad := core.AgentsReport{Header: core.Header{State: core.NotConnected, Reason: "feed gone"}}
	reads := []core.AgentsReport{fixtureAgents(), bad, fixtureAgents()}
	m := fedMonitor(&reads)
	var mm tea.Model = m
	mm, _ = mm.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	mm = monRun(mm, m.Init())
	mm = monRun(mm, m.fetch())
	if len(m.rep.Agents) == 0 || !strings.Contains(m.notice, "feed gone") || !strings.Contains(m.View(), "refresh failed: feed gone") {
		t.Fatalf("notice %q agents %d", m.notice, len(m.rep.Agents))
	}
	mm = monRun(mm, m.fetch())
	if m.notice != "" {
		t.Fatalf("a good read did not clear the notice: %q", m.notice)
	}
	_ = mm
}

func TestMonitorKeysAndSchedule(t *testing.T) {
	reads := []core.AgentsReport{fixtureAgents()}
	m := fedMonitor(&reads)
	var mm tea.Model = m
	mm = monRun(mm, m.Init())
	key := func(r rune) { mm, _ = mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}) }
	key('G')
	if m.sel != len(m.rep.Agents)-1 {
		t.Fatalf("G -> %d", m.sel)
	}
	key('g')
	key('k') // clamped at the top
	if m.sel != 0 {
		t.Fatalf("g,k -> %d", m.sel)
	}
	key('t')
	if m.themeIdx != 0 { // mono wraps around to auto
		t.Fatalf("theme index %d", m.themeIdx)
	}
	if _, cmd := mm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}}); cmd == nil {
		t.Fatal("q did not quit")
	}
	// a tick while a read is in flight does not start a second one
	m.busy = true
	if _, cmd := m.Update(monitorTickMsg{}); cmd == nil {
		t.Fatal("tick with a read in flight must reschedule")
	}
	if !m.busy {
		t.Fatal("tick changed the in-flight state")
	}
	// the CPU history is bounded
	for i := 0; i < 3*monitorHistory; i++ {
		m.accept(fixtureAgents())
	}
	if len(m.cpu) != monitorHistory {
		t.Fatalf("history %d", len(m.cpu))
	}
}

func TestMonitorSnapshotIsPlain(t *testing.T) {
	out := MonitorSnapshot(fixtureAgents(), 100, 30, monitorNow)
	if strings.Contains(out, "\x1b") || !strings.Contains(out, "CPU") || !strings.Contains(out, "Agents 6") {
		t.Fatalf("%s", out)
	}
}
