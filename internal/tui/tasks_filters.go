package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/query"
)

var (
	keyFilterSave  = key.NewBinding(key.WithKeys("ctrl+s", "ctrl+o"), key.WithHelp("ctrl+s/o", "save/apply filter"))
	keyRecall      = key.NewBinding(key.WithKeys("ctrl+p", "ctrl+n"), key.WithHelp("ctrl+p/n", "recent"))
	keyPickEnter   = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "apply"))
	keyPickPin     = key.NewBinding(key.WithKeys("p"), key.WithHelp("p", "pin/unpin"))
	keyPickDefault = key.NewBinding(key.WithKeys("P"), key.WithHelp("P", "toggle startup default"))
	keyPickDelete  = key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "delete"))
)

type filterMode int

const (
	filterNone   filterMode = iota
	filterName              // typing the name of the query being saved
	filterPick              // choosing a saved filter
	filterDelete            // confirming a delete
)

// filterUI is the saved-filter prompt and picker.
type filterUI struct {
	store core.SavedFilters
	mode  filterMode
	name  string
	err   string
	cur   int
	list  []core.SavedFilter

	startupDefault bool
	defaultName    string
}

// recallState walks the recent `/` queries with ctrl+p and ctrl+n while typing one.
type recallState struct {
	hist  core.SearchHistory
	on    bool
	items []string // oldest first
	pos   int
	draft string
}

// openSave asks for a name for the query on screen.
func (f *filterUI) openSave(text string, valid bool) string {
	switch {
	case strings.TrimSpace(text) == "" || !valid:
		return "type a query with / first: ctrl+s saves it under a name"
	case f.store.Path == "":
		return "saved filters are not kept in this session"
	}
	f.mode, f.name, f.err = filterName, "", ""
	return ""
}

// scopeFilterOverlay selects the store once, when the overlay opens.
func (s *tasksSection) scopeFilterOverlay() {
	kanban := s.list.cur == viewKanban
	s.fil.store.Board, s.fil.store.Kanban = false, kanban
	s.fil.startupDefault = kanban
}

func (s *tasksSection) openSave() {
	s.scopeFilterOverlay()
	s.notice = s.fil.openSave(s.list.text, s.list.qerr == nil)
	if s.fil.mode == filterName {
		s.list.typing = false
	}
}

// openPicker lists the saved filters.
func (f *filterUI) openPicker() string {
	f.cur, f.err = 0, ""
	f.reload("")
	if f.mode == filterNone {
		return "no saved filters yet: type a query with / and press ctrl+s"
	}
	return ""
}

// typingKey is the extra keys while the `/` query is being typed: enter records it in the recent
// list (the section's own handler still keeps it), ctrl+p and ctrl+n walk that list, ctrl+s saves it.
func (s *tasksSection) typingKey(k tea.KeyMsg) (tea.Cmd, bool) {
	l, r := &s.list, &s.rec
	switch k.Type {
	case tea.KeyEnter:
		if l.qerr == nil {
			_ = r.hist.Add(core.HistoryTasksFilter, l.text) // a busy file only means this query is not recalled later
		}
		r.on = false
		return nil, false
	case tea.KeyCtrlP, tea.KeyCtrlN:
		if !r.on {
			r.items, r.pos, r.draft, r.on = r.hist.Load(core.HistoryTasksFilter), 0, l.text, true
			r.pos = len(r.items)
		}
		switch {
		case k.Type == tea.KeyCtrlP && r.pos > 0:
			r.pos--
			l.text = r.items[r.pos]
		case k.Type == tea.KeyCtrlN && r.pos < len(r.items):
			r.pos++
			l.text = r.draft
			if r.pos < len(r.items) {
				l.text = r.items[r.pos]
			}
		default:
			return nil, true
		}
		s.reparse()
		return nil, true
	case tea.KeyCtrlS:
		s.openSave()
		return nil, true
	case tea.KeyEsc:
		r.on = false
	}
	return nil, false
}

// filterOverlayKey handles the keys of the name prompt, the picker and the delete confirmation.
func (f *filterUI) filterOverlayKey(k tea.KeyMsg, text string, apply func(string, query.Query)) string {
	var notice string
	switch f.mode {
	case filterName:
		switch k.Type {
		case tea.KeyEsc:
			f.mode = filterNone
		case tea.KeyBackspace:
			if r := []rune(f.name); len(r) > 0 {
				f.name, f.err = string(r[:len(r)-1]), ""
			}
		case tea.KeyEnter:
			if err := f.store.Save(f.name, text); err != nil {
				f.err = strings.TrimPrefix(core.Sanitize(err.Error()), "saved filters: ")
				return ""
			}
			notice = fmt.Sprintf("saved filter %q", san(f.name))
			f.mode = filterNone
		case tea.KeyRunes, tea.KeySpace:
			f.name, f.err = f.name+string(k.Runes), ""
		}
	case filterPick:
		switch {
		case key.Matches(k, keyBack):
			f.mode = filterNone
		case key.Matches(k, keyUp):
			f.cur = max(0, f.cur-1)
		case key.Matches(k, keyDown):
			f.cur = min(len(f.list)-1, f.cur+1)
		case key.Matches(k, keyPickEnter):
			sf := f.list[f.cur]
			f.mode = filterNone
			q, err := query.Parse(sf.Query)
			if err != nil { // never replace a working query with an invalid one
				return fmt.Sprintf("filter %q no longer parses", san(sf.Name))
			}
			apply(sf.Query, q)
			return fmt.Sprintf("applied filter %q", san(sf.Name))
		case key.Matches(k, keyPickPin), f.startupDefault && key.Matches(k, keyPickDefault):
			name := f.list[f.cur].Name
			toggle := f.store.TogglePin
			if key.Matches(k, keyPickDefault) {
				toggle = f.store.ToggleDefault
			}
			if err := toggle(name); err != nil {
				f.err = strings.TrimPrefix(core.Sanitize(err.Error()), "saved filters: ")
				return ""
			}
			f.err = ""
			f.reload(name)
		case key.Matches(k, keyPickDelete):
			f.mode = filterDelete
		}
	case filterDelete:
		switch {
		case key.Matches(k, keyYes):
			name := f.list[f.cur].Name
			if err := f.store.Delete(name); err != nil {
				f.err = strings.TrimPrefix(core.Sanitize(err.Error()), "saved filters: ")
				f.mode = filterPick
				return f.err
			}
			f.err = ""
			notice = fmt.Sprintf("deleted filter %q", san(name))
			f.reload("")
		case key.Matches(k, keyNo):
			f.mode = filterPick
		}
	}
	return notice
}

func (f *filterUI) reload(selected string) {
	f.list = f.store.List()
	f.defaultName = ""
	if len(f.list) == 0 {
		f.mode = filterNone
		return
	}
	f.cur = min(f.cur, len(f.list)-1)
	f.mode = filterPick
	if f.startupDefault {
		if sf, ok := f.store.Default(); ok {
			f.defaultName = sf.Name
		}
	}
	for i, item := range f.list {
		if item.Name == selected {
			f.cur = i
			break
		}
	}
}

func (s *tasksSection) restoreKanbanDefault() {
	store := core.SavedFilters{Path: s.fil.store.Path, Kanban: true}
	if sf, ok := store.Default(); ok {
		if q, err := query.Parse(sf.Query); err == nil {
			s.applyFilter(sf.Query, q)
		}
	}
}

func (s *tasksSection) applyFilter(text string, q query.Query) {
	l := &s.list
	l.text, l.q, l.qerr = text, q, nil
	s.recompute()
	s.moved()
}

func (f *filterUI) bindings(w int) []key.Binding {
	switch f.mode {
	case filterName:
		return []key.Binding{key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "save")), key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "cancel"))}
	case filterDelete:
		return []key.Binding{keyYes, keyNo}
	}
	if w < 60 { // a narrow footer must keep "q quit"
		return []key.Binding{keyPickEnter, keyBack}
	}
	bindings := []key.Binding{keyPickEnter, keyPickDelete, keyPickPin}
	if f.startupDefault {
		bindings = append(bindings, keyPickDefault)
	}
	return append(bindings, keyBack, moveBindings()[0])
}

// pickWindow is the first row to draw so that cur is visible in rows rows.
func pickWindow(cur, n, rows int) int {
	if rows <= 0 || n <= rows {
		return 0
	}
	return max(0, min(cur-rows/2, n-rows))
}

// filterView is the screen of the name prompt, the picker and the delete confirmation.
func (f *filterUI) filterView(th Theme, w, h int, text string) []string {
	inner := innerW(w)
	switch f.mode {
	case filterName:
		body := wrap(th.Text(KindMuted, "query: ")+san(text), inner)
		body = append(body, "")
		body = append(body, fieldRows(th, []formField{{label: "Name", value: f.name}}, 0, inner)...)
		if f.err != "" {
			body = append(body, "")
			body = append(body, wrap(th.Text(KindFail, san(f.err)), inner)...)
		}
		return box(th, "Save this filter", body, w, h)
	case filterDelete:
		sf := f.list[f.cur]
		body := wrap("delete the saved filter "+th.Header.Render(san(sf.Name))+"?", inner)
		body = append(body, wrap(th.Text(KindMuted, san(sf.Query)), inner)...)
		return reviewBox(th, "Delete this filter", body, w, h)
	}
	rows := max(h-panelChromeH, 1)
	if h <= 0 {
		rows = len(f.list)
	}
	var body []string
	if f.err != "" {
		body = append(body, th.Text(KindFail, th.Trunc(san(f.err), inner)))
		rows--
	}
	top := pickWindow(f.cur, len(f.list), rows)
	for i := top; i < len(f.list) && i < top+rows; i++ {
		sf := f.list[i]
		name := san(sf.Name)
		if sf.Name == f.defaultName {
			name = "[default] " + name
		}
		if sf.Pinned {
			name = "* " + name
		}
		line := "  " + name + "  " + th.Text(KindMuted, san(sf.Query))
		if i == f.cur {
			line = th.Selected.Render(padTo(th.Trunc(th.GS("▸ ")+name+"  "+san(sf.Query), inner), inner))
		} else {
			line = th.Trunc(line, inner)
		}
		body = append(body, line)
	}
	return box(th, fmt.Sprintf("Saved filters (%d)", len(f.list)), body, w, h)
}
