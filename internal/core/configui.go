package core

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// UIConfig is what the user chose to leave out of the front ends: tabs, Tasks views, footer hints, the
// Doctor indicator's wording and optional table columns. It is stored as the "ui" object of a settings file
// (global or project; the project's value wins per key) and addressed with dotted keys: ui.hidden_tabs,
// ui.hidden_views, ui.hide_footer_hints, ui.hide_doctor_details, ui.columns.tasks.
type UIConfig struct {
	HiddenTabs  []string `json:"hidden_tabs,omitempty"`
	HiddenViews []string `json:"hidden_views,omitempty"`
	// The booleans are pointers so a project file can say false over a global true.
	HideFooterHints   *bool `json:"hide_footer_hints,omitempty"`
	HideDoctorDetails *bool `json:"hide_doctor_details,omitempty"`
	// Columns are the optional columns to leave out of a view's table, by view name.
	Columns map[string][]string `json:"columns,omitempty"`
}

// The names a setting may hide, as the front ends call them (lower case).
var (
	// UIViewNames are the Tasks views and panels that can be hidden. List is the base view and stays.
	UIViewNames = []string{"kanban", "graph", "insights", "history", "search", "welcome"}
	// UIColumnViews maps a view to the optional columns of its table that can be hidden. The columns that
	// say which task a row is (id, title, status, priority) cannot be.
	UIColumnViews = map[string][]string{"tasks": {"dep", "type", "age", "who", "labels"}}
)

// UITabNames are the tabs that can be hidden: every fleet domain.
func UITabNames() []string {
	out := make([]string, len(DomainOrder))
	for i, d := range DomainOrder {
		out[i] = string(d)
	}
	return out
}

func boolText(b *bool) string {
	if b == nil {
		return ""
	}
	return strconv.FormatBool(*b)
}

// parseBoolText reads true/false (also on/off, yes/no, 1/0); "" is unset (nil).
func parseBoolText(key, val string) (*bool, error) {
	var b bool
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "":
		return nil, nil
	case "true", "on", "yes", "1":
		b = true
	case "false", "off", "no", "0":
	default:
		return nil, fmt.Errorf("%s must be true or false", key)
	}
	return &b, nil
}

// parseNameList reads a comma- or space-separated list of names, each one of allowed (case ignored),
// without repeats and in the order given. "" is the empty list.
func parseNameList(key, val string, allowed []string) ([]string, error) {
	var out []string
	for _, w := range strings.FieldsFunc(val, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		w = strings.ToLower(w)
		if !slices.Contains(allowed, w) {
			return nil, fmt.Errorf("%s: %q is not one of %s", key, Sanitize(w), strings.Join(allowed, ", "))
		}
		if !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out, nil
}

// setUI sets one ui.* key from its text; ok is false when key is not a ui key.
func (c *Config) setUI(key, val string) (ok bool, err error) {
	switch {
	case key == "ui": // the whole object: only "" is accepted, and it shows everything again
		if strings.TrimSpace(val) != "" {
			return true, fmt.Errorf(`"ui" only takes "" (it resets every ui.* setting: show everything)`)
		}
		c.UI = UIConfig{}
	case key == "ui.hidden_tabs":
		l, err := parseNameList(key, val, UITabNames())
		if err == nil && len(l) >= len(DomainOrder) {
			err = fmt.Errorf("%s: at least one tab must stay visible", key)
		}
		if err != nil {
			return true, err
		}
		c.UI.HiddenTabs = l
	case key == "ui.hidden_views":
		l, err := parseNameList(key, val, UIViewNames)
		if err != nil {
			return true, err
		}
		c.UI.HiddenViews = l
	case key == "ui.hide_footer_hints" || key == "ui.hide_doctor_details":
		b, err := parseBoolText(key, val)
		if err != nil {
			return true, err
		}
		if key == "ui.hide_footer_hints" {
			c.UI.HideFooterHints = b
		} else {
			c.UI.HideDoctorDetails = b
		}
	case strings.HasPrefix(key, "ui.columns."):
		view := strings.TrimPrefix(key, "ui.columns.")
		allowed, known := UIColumnViews[view]
		if !known {
			return true, fmt.Errorf("unknown setting %q (known: %s)", key, strings.Join(ConfigKeys, ", "))
		}
		l, err := parseNameList(key, val, allowed)
		if err != nil {
			return true, err
		}
		if len(l) == 0 {
			delete(c.UI.Columns, view)
			if len(c.UI.Columns) == 0 {
				c.UI.Columns = nil
			}
			return true, nil
		}
		if c.UI.Columns == nil {
			c.UI.Columns = map[string][]string{}
		}
		c.UI.Columns[view] = l
	default:
		return false, nil
	}
	return true, nil
}

// getUI is the text of one ui.* key ("" when not set).
func (c Config) getUI(key string) (string, bool) {
	switch {
	case key == "ui": // a stable one-line summary, for the plan's "before" guard
		var parts []string
		for _, k := range []string{"ui.hidden_tabs", "ui.hidden_views", "ui.hide_footer_hints", "ui.hide_doctor_details", "ui.columns.tasks"} {
			v, _ := c.getUI(k)
			parts = append(parts, k+"="+v)
		}
		return strings.Join(parts, ";"), true
	case key == "ui.hidden_tabs":
		return strings.Join(c.UI.HiddenTabs, ","), true
	case key == "ui.hidden_views":
		return strings.Join(c.UI.HiddenViews, ","), true
	case key == "ui.hide_footer_hints":
		return boolText(c.UI.HideFooterHints), true
	case key == "ui.hide_doctor_details":
		return boolText(c.UI.HideDoctorDetails), true
	case strings.HasPrefix(key, "ui.columns."):
		if _, ok := UIColumnViews[strings.TrimPrefix(key, "ui.columns.")]; ok {
			return strings.Join(c.UI.Columns[strings.TrimPrefix(key, "ui.columns.")], ","), true
		}
	}
	return "", false
}

// Normalized is the settings as the front ends apply them: names that are not hideable are dropped, and a
// list that would hide every tab is ignored (at least one tab always stays).
func (u UIConfig) Normalized() UIConfig {
	keep := func(l, allowed []string) []string {
		var out []string
		for _, w := range l {
			if w = strings.ToLower(w); slices.Contains(allowed, w) && !slices.Contains(out, w) {
				out = append(out, w)
			}
		}
		return out
	}
	u.HiddenTabs = keep(u.HiddenTabs, UITabNames())
	if len(u.HiddenTabs) >= len(DomainOrder) {
		u.HiddenTabs = nil
	}
	u.HiddenViews = keep(u.HiddenViews, UIViewNames)
	cols := map[string][]string{}
	for view, l := range u.Columns {
		if l = keep(l, UIColumnViews[view]); len(l) > 0 {
			cols[view] = l
		}
	}
	u.Columns = nil
	if len(cols) > 0 {
		u.Columns = cols
	}
	return u
}

// TabHidden says whether a tab (a domain name such as "leases") is hidden.
func (u UIConfig) TabHidden(name string) bool {
	return slices.Contains(u.HiddenTabs, strings.ToLower(name))
}

// ViewHidden says whether a Tasks view or panel (kanban, graph, insights, history, search, welcome) is hidden.
func (u UIConfig) ViewHidden(name string) bool {
	return slices.Contains(u.HiddenViews, strings.ToLower(name))
}

// ColumnHidden says whether column of view's table is hidden.
func (u UIConfig) ColumnHidden(view, column string) bool {
	return slices.Contains(u.Columns[view], column)
}

// FooterHintsHidden and DoctorDetailsHidden are the two switches, false when unset.
func (u UIConfig) FooterHintsHidden() bool { return u.HideFooterHints != nil && *u.HideFooterHints }
func (u UIConfig) DoctorDetailsHidden() bool {
	return u.HideDoctorDetails != nil && *u.HideDoctorDetails
}
