package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/query"
)

type boardFilter struct {
	text    string
	draft   string
	before  string
	typing  bool
	q       query.Query
	err     error
	visible core.BoardReport
}

// Keep the complete read for global search, unread tracking and the composer.
// Everything indexed by the list cursor uses the same filtered snapshot.
func (s *boardSection) visibleReport() core.BoardReport {
	if s.filter.q.Empty() {
		return s.report
	}
	return s.filter.visible
}

func (s *boardSection) refilter() {
	s.filter.visible = s.report.Filter(s.filter.q, nowFn())
	ids := s.ids()
	before := s.selected
	s.reanchor(ids, true)
	s.settle(len(ids))
	if len(ids) == 0 || s.selected != before {
		s.detailOff = 0
	}
}

func (s *boardSection) setFilter(text string, q query.Query) {
	s.filter.text, s.filter.q, s.filter.err = text, q, nil
	s.drilled, s.detailOff = false, 0
	s.refilter()
}

func (s *boardSection) filterKey(k tea.KeyMsg) {
	f := &s.filter
	switch k.Type {
	case tea.KeyCtrlS:
		s.notice = s.fil.openSave(f.text, f.err == nil)
		if s.fil.mode == filterName {
			f.typing = false
		}
		return
	case tea.KeyEsc:
		f.typing = false
		q, _ := query.ParseBoard(f.before) // the query in force when editing started
		s.setFilter(f.before, q)
		return
	case tea.KeyEnter:
		if f.err == nil {
			f.typing = false
		}
		return
	case tea.KeyBackspace:
		if r := []rune(f.draft); len(r) > 0 {
			f.draft = string(r[:len(r)-1])
		}
	case tea.KeyCtrlU:
		f.draft = ""
	case tea.KeyRunes, tea.KeySpace:
		f.draft = string(cleanQuery(append([]rune(f.draft), k.Runes...)))
	default:
		return
	}
	q, err := query.ParseBoard(f.draft)
	if err != nil {
		f.err = err // keep the last valid filter while editing
		return
	}
	s.setFilter(f.draft, q)
}

func (s *boardSection) filterLine() string {
	f := &s.filter
	if f.typing {
		lines := wrap(san(f.draft)+"_", max(s.width()-2, 1))
		return "/ " + lines[len(lines)-1]
	}
	if f.text != "" {
		return "Filter (esc clears): " + san(f.text)
	}
	return ""
}
