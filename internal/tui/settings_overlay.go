package tui

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
)

// The settings overlay (`,`): one checklist of the parts of the interface the user may leave out (tabs, Tasks views,
// footer hints, health indicator wording, Tasks columns). A checked row is shown. Space stages the change as the same plan
// `config set` makes; y applies it (recorded in the audit log like any settings write), n cancels. The change goes to
// the global file or, with `l`, this project's file, and takes effect at once.

var (
	keyOpenSettings = key.NewBinding(key.WithKeys(","), key.WithHelp(",", "settings"))
	keySettingsPick = key.NewBinding(key.WithKeys(" ", "enter"), key.WithHelp("space", "show/hide"))
	keySettingsLvl  = key.NewBinding(key.WithKeys("l"), key.WithHelp("l", "file"))
	keySettingsAll  = key.NewBinding(key.WithKeys("R"), key.WithHelp("R", "show everything"))
	keySettingsExit = key.NewBinding(key.WithKeys("esc", "q", ","), key.WithHelp("esc", "close"))
	keySettingsPane = key.NewBinding(key.WithKeys("tab", "shift+tab", "left", "right", "h"), key.WithHelp("tab", "pane"))
)

type settingsKind int

const (
	rowTab settingsKind = iota
	rowView
	rowFooter
	rowDoctor
	rowColumn
)

type settingsRow struct {
	kind settingsKind
	name string // the tab, view or column name; "" for the two switches
}

func (r settingsRow) key() string {
	switch r.kind {
	case rowTab:
		return "ui.hidden_tabs"
	case rowView:
		return "ui.hidden_views"
	case rowFooter:
		return "ui.hide_footer_hints"
	case rowDoctor:
		return "ui.hide_doctor_details"
	}
	return "ui.columns.tasks"
}

func (r settingsRow) label() string {
	switch r.kind {
	case rowTab:
		return "Tab " + core.DomainID(r.name).Title()
	case rowView:
		if r.name == "welcome" {
			return "First-run screen"
		}
		return "Tasks view " + r.name
	case rowFooter:
		return "Key hints on the bottom line"
	case rowDoctor:
		return "Health indicator wording"
	}
	return "Tasks column " + r.name
}

func settingsRows() []settingsRow {
	var rows []settingsRow
	for _, t := range core.UITabNames() {
		rows = append(rows, settingsRow{rowTab, t})
	}
	for _, v := range core.UIViewNames {
		rows = append(rows, settingsRow{rowView, v})
	}
	rows = append(rows, settingsRow{rowFooter, ""}, settingsRow{rowDoctor, ""})
	for _, c := range core.UIColumnViews["tasks"] {
		rows = append(rows, settingsRow{rowColumn, c})
	}
	return rows
}

// The panes of Settings: the interface checklist and Diagnostics (the health checks, once the Doctor panel).
const (
	paneInterface = iota
	paneDiagnostics
)

type settingsOverlay struct {
	pane     int
	doc      *doctorSection
	th       Theme
	rows     []settingsRow
	cur, off int
	level    string // core.LevelGlobal or core.LevelProject: the file a change is written to
	global   core.ConfigStore
	projPath string
	cwd      string
	eff      core.EffectiveConfig
	demo     bool

	staged *core.ConfigSetPlan
	store  core.ConfigStore // the file the staged plan writes
	note   string           // what the last action did or why it did not
	rows2  int              // visible rows at the last draw
}

// shown is whether the row's thing is visible now (the effective setting: project over global).
func (o *settingsOverlay) shown(r settingsRow) bool {
	u := o.eff.Config.UI
	switch r.kind {
	case rowTab:
		return !u.TabHidden(r.name)
	case rowView:
		return !u.ViewHidden(r.name)
	case rowFooter:
		return !u.FooterHintsHidden()
	case rowDoctor:
		return !u.DoctorDetailsHidden()
	}
	return !u.ColumnHidden("tasks", r.name)
}

func (o *settingsOverlay) reload() {
	if eff, err := core.LoadEffective(o.global, o.cwd); err == nil {
		o.eff = eff
		o.projPath = eff.ProjectPath
		if o.projPath == "" {
			o.projPath = core.ProjectConfigPath(o.cwd)
		}
	}
}

// openDoctor shows Settings on its Diagnostics pane and runs the checks again.
func (m *Model) openDoctor() tea.Cmd {
	if m.settings == nil {
		m.openSettings()
	}
	m.settings.pane = paneDiagnostics
	return m.doctor.open()
}

// diagnosticsOpen is whether the Diagnostics pane is on screen.
func (m *Model) diagnosticsOpen() bool {
	return m.settings != nil && m.settings.pane == paneDiagnostics
}

func (m *Model) openSettings() {
	cwd, _ := os.Getwd()
	if m.cwd != nil {
		cwd = m.cwd()
	}
	o := &settingsOverlay{th: m.th, rows: settingsRows(), level: core.LevelGlobal, global: m.cfgStore, cwd: cwd, demo: m.doctor.demo, doc: m.doctor}
	o.reload()
	if o.demo {
		o.note = "demo data has no settings of its own: nothing here can be changed"
	}
	m.settings = o
}

// newValue is the text that makes row r flip, from the effective setting (a list the user sees minus or plus the name).
func (o *settingsOverlay) newValue(r settingsRow) (string, error) {
	u := o.eff.Config.UI
	toggle := func(list []string, order []string) string {
		var out []string
		for _, n := range order {
			has := containsStr(list, n)
			if n == r.name {
				has = !has
			}
			if has {
				out = append(out, n)
			}
		}
		return strings.Join(out, ",")
	}
	switch r.kind {
	case rowTab:
		v := toggle(u.HiddenTabs, core.UITabNames())
		if len(strings.Split(v, ",")) >= len(core.DomainOrder) {
			return "", fmt.Errorf("at least one tab must stay visible")
		}
		return v, nil
	case rowView:
		return toggle(u.HiddenViews, core.UIViewNames), nil
	case rowColumn:
		return toggle(u.Columns["tasks"], core.UIColumnViews["tasks"]), nil
	case rowFooter:
		return fmt.Sprint(!u.FooterHintsHidden()), nil
	}
	return fmt.Sprint(!u.DoctorDetailsHidden()), nil
}

func containsStr(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func (o *settingsOverlay) storeFor() (core.ConfigStore, bool) {
	if o.level == core.LevelProject {
		if o.projPath == "" {
			return core.ConfigStore{}, false
		}
		return core.ConfigStore{Path: o.projPath}, true
	}
	return o.global, true
}

// stage plans a change of key to value in the chosen file and waits for y.
func (o *settingsOverlay) stage(key, value string) {
	if o.demo {
		o.note = "demo data has no settings of its own: nothing here can be changed"
		return
	}
	st, ok := o.storeFor()
	if !ok {
		o.note = "this folder is not in a project: there is no project file to write"
		return
	}
	p, err := core.PlanConfigSet(st, key, value)
	if err != nil {
		o.note = "not changed: " + san(err.Error())
		return
	}
	o.staged, o.store, o.note = &p, st, ""
}

func (o *settingsOverlay) confirmLine() string {
	file := "the global file"
	if o.level == core.LevelProject {
		file = "this project's file"
	}
	return strings.Join(o.staged.Lines, "; ") + " in " + file
}

// settingsKey handles a key while the overlay is open.
func (m *Model) settingsKey(k tea.KeyMsg, hidden bool) (tea.Model, tea.Cmd) {
	o := m.settings
	if o.staged != nil { // a decision is on the screen: y or n, nothing else
		switch {
		case key.Matches(k, keyYes):
			if bw, bh := m.bodySize(); hidden || !o.asked(bw, bh) {
				return m, nil // the question is not on the screen: y waits for room
			}
			plan := o.staged.Confirm()
			o.staged = nil
			if _, _, err := core.ApplyConfigSet(context.Background(), o.store, m.audit, plan); err != nil {
				o.note = "not changed: " + san(err.Error())
				return m, nil
			}
			o.reload()
			o.note = "saved"
			return m, m.applyUI(o.eff.Config.UI)
		case key.Matches(k, keyNo):
			o.staged, o.note = nil, "cancelled"
		}
		return m, nil
	}
	o.note = ""
	if o.pane == paneDiagnostics {
		switch {
		case m.doctor.Capturing() && !hidden: // a question waits: any key but y cancels it, and does nothing else
			return m, m.doctor.key(k)
		case key.Matches(k, keyDoctorClose):
			m.settings = nil
		case key.Matches(k, keySettingsPane):
			o.pane = paneInterface
		case !hidden:
			return m, m.doctor.key(k)
		}
		return m, nil
	}
	switch {
	case key.Matches(k, keySettingsExit):
		m.settings = nil
	case hidden:
	case key.Matches(k, keyDoctor, keySettingsPane):
		return m, m.openDoctor()
	case k.Type == tea.KeyUp || k.String() == "k":
		o.cur = max(o.cur-1, 0)
	case k.Type == tea.KeyDown || k.String() == "j":
		o.cur = min(o.cur+1, len(o.rows)-1)
	case key.Matches(k, keySettingsLvl):
		if o.level == core.LevelGlobal {
			if o.projPath == "" {
				o.note = "this folder is not in a project: only the global file can be written"
			} else {
				o.level = core.LevelProject
			}
		} else {
			o.level = core.LevelGlobal
		}
	case key.Matches(k, keySettingsAll):
		o.stage("ui", "")
	case key.Matches(k, keySettingsPick):
		r := o.rows[o.cur]
		v, err := o.newValue(r)
		if err != nil {
			o.note = err.Error()
			return m, nil
		}
		o.stage(r.key(), v)
	}
	return m, nil
}

func (o *settingsOverlay) bindings() []key.Binding {
	if o.staged != nil {
		return []key.Binding{keyYes, keyNo}
	}
	if o.pane == paneDiagnostics {
		return o.doc.Bindings()
	}
	return []key.Binding{keySettingsExit, keySettingsPane, keySettingsPick, keySettingsLvl, keySettingsAll, keyViewerScroll}
}

// view draws the checklist in a body w wide and h tall.
func (o *settingsOverlay) view(w, h int) []string {
	if o.pane == paneDiagnostics {
		return o.doc.view(w, h)
	}
	th := o.th
	file := "global file"
	if o.level == core.LevelProject {
		file = "this project's file"
	}
	head := th.Text(KindMuted, "[x] shown, [ ] hidden. Changes go to the "+file+" (l switches).")
	var lines []string
	for i, r := range o.rows {
		mark := "[ ]"
		if o.shown(r) {
			mark = "[x]"
		}
		src := ""
		if s := o.eff.Sources[r.key()]; s != "" {
			src = th.Text(KindMuted, "  ("+s+")")
		}
		line := mark + " " + r.label() + src
		if i == o.cur {
			line = th.Selected.Render(th.G("▸") + " " + line)
		} else {
			line = "  " + line
		}
		lines = append(lines, line)
	}
	foot := o.footLines(innerW(w))
	if room := h - panelChromeH - 1 - len(foot); h > 0 && room > 0 { // the list gives way, never the row under the cursor or the question
		lines = windowLines(th, lines, o.cur, room, &o.off)
	}
	return box(th, "Settings - Interface", append(append([]string{head}, lines...), foot...), w, h)
}

// footLines is what is under the checklist: the question a staged change waits on, or the last note.
func (o *settingsOverlay) footLines(inner int) []string {
	text := o.note
	if o.staged != nil {
		text = o.confirmLine() + ": y apply, n cancel"
	}
	if text == "" {
		return nil
	}
	return append([]string{""}, wrap(o.th.Text(KindWarn, san(text)), inner)...)
}

// asked is whether the whole question of the staged change is on screen in a body w wide and h tall: with
// it the panel holds its frame, the line above the list and at least one row.
func (o *settingsOverlay) asked(w, h int) bool {
	return o.staged != nil && (h <= 0 || h-panelChromeH-1-len(o.footLines(innerW(w))) >= 1)
}

// uiSetter is implemented by a section that follows the interface settings live.
type uiSetter interface{ setUI(u core.UIConfig) }

// applyUI makes new interface settings take effect: tabs that are now hidden stop (and are dropped), tabs that are
// shown again are built and started, and the sections that follow the settings are told.
func (m *Model) applyUI(u core.UIConfig) tea.Cmd {
	u = u.Normalized()
	m.ui = u
	was := m.tabs[m.sel].name
	have := map[string]tab{}
	for _, t := range m.tabs {
		have[t.name] = t
	}
	bw, bh := m.bodySize()
	m.rebuilt++
	var tabs []tab
	var cmds []tea.Cmd
	for _, d := range core.DomainOrder {
		name := d.Title()
		if u.TabHidden(string(d)) {
			if t, ok := have[name]; ok {
				if dd, ok := t.sec.(deactivator); ok {
					dd.deactivate()
				}
			}
			continue
		}
		t, ok := have[name]
		if !ok {
			t = m.build(d)
			if g, ok := t.sec.(genSetter); ok {
				g.setGen(m.rebuilt << 20) // past any count an earlier section of this tab reached
			}
			t.sec.SetTheme(m.th)
			_, c := t.sec.Update(tea.WindowSizeMsg{Width: bw, Height: bh})
			cmds = append(cmds, c, t.sec.Init())
			if dd, ok := t.sec.(deactivator); ok {
				dd.deactivate()
			}
		}
		tabs = append(tabs, t)
	}
	m.tabs = tabs
	m.sel = 0
	for i, t := range m.tabs {
		if t.name == was {
			m.sel = i
		}
	}
	if m.tabs[m.sel].name != was { // the tab on screen was hidden: the first one shows now
		cmds = append(cmds, m.goTo(m.sel))
	} else if a, ok := m.tabs[m.sel].sec.(activator); ok {
		cmds = append(cmds, a.activate())
	}
	for _, t := range m.tabs {
		if s, ok := inner(t.sec).(uiSetter); ok {
			s.setUI(u)
		}
	}
	m.syncHosts()
	return tea.Batch(cmds...)
}
