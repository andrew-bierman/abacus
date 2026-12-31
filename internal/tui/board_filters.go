package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/query"
)

type boardFilter struct {
	text    string
	before  string // active query when editing began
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
	// The visible row set is a fit input: a line fitted against one set is
	// wrong for another, even at the same width and revision.
	s.rev++
	s.filter.visible = s.report.Filter(s.filter.q, nowFn())
	ids := s.ids()
	before := s.selected
	s.reanchor(ids, true)
	s.settle(len(ids))
	if len(ids) == 0 {
		s.selected = ""
	}
	if s.selected != before {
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
		f.typing, f.text = false, f.before
	case tea.KeyEnter:
		if f.err == nil {
			f.typing = false
		}
		return
	case tea.KeyBackspace:
		f.text = dropLast(f.text)
	case tea.KeyCtrlU:
		f.text = ""
	case tea.KeyRunes, tea.KeySpace:
		f.text = string(cleanQuery([]rune(f.text + typedLine(k))))
	default:
		return
	}
	q, err := query.Parse(f.text)
	if err != nil {
		f.err = err // keep the last valid filter while editing
		return
	}
	s.setFilter(f.text, q)
}

func (s *boardSection) filterLine() string {
	f := &s.filter
	if f.typing {
		lines := wrap(san(f.text)+"_", max(s.width()-2, 1))
		return "/ " + lines[len(lines)-1]
	}
	if f.text != "" {
		return "Filter (esc clears): " + san(f.text)
	}
	return ""
}
