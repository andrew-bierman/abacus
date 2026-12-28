package pace

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseLimitsValidShapes(t *testing.T) {
	doc := `{
  "watch": {
    "repairs": {"from": "repairs", "title": "Share of changes that were repairs", "max": 50, "unit": "%", "why": "Too much rework"},
    "taken-back": {"from": "taken-back", "title": "Changes taken back", "max": 2, "unit": "", "why": "Changes should stick"},
    "shipped-floor": {"title": "Changes shipped", "min": 4, "why": "Too little gets done"},
    "lead-time": {"from": "lead-time", "title": "Time to land", "max": 24, "unit": "h", "why": "Slow landings", "hours": 48},
    "repair-alias": {"from": "revert", "title": "Reverts", "max": 1, "why": "Undone work"}
  }
}`
	lim, err := ParseLimits([]byte(doc))
	if err != nil {
		t.Fatalf("ParseLimits: %v", err)
	}
	if len(lim) != 5 {
		t.Fatalf("len = %d, want 5", len(lim))
	}
	if got := lim["repairs"]; got.From != FromRepairs || got.Max == nil || *got.Max != 50 || got.Min != nil || got.Unit != "%" || got.Title == "" || got.Why == "" {
		t.Fatalf("repairs = %+v", got)
	}
	if got := lim["shipped-floor"]; got.From != FromShipped || got.Min == nil || *got.Min != 4 || got.Max != nil {
		t.Fatalf("shipped-floor = %+v", got)
	}
	if got := lim["lead-time"]; got.From != FromToLand || got.Hours == nil || *got.Hours != 48 {
		t.Fatalf("lead-time = %+v", got)
	}
	if got := lim["repair-alias"]; got.From != FromTakenBack {
		t.Fatalf("revert alias = %q, want %q", got.From, FromTakenBack)
	}

	top := `{"shipped":{"title":"Ship","why":"Because","from":"shipped","min":0}}`
	lim, err = ParseLimits([]byte(top))
	if err != nil {
		t.Fatal(err)
	}
	if got := lim["shipped"]; got.From != FromShipped || got.Min == nil || *got.Min != 0 {
		t.Fatalf("top-level min 0 = %+v", got)
	}

	wrapped := `{"limits":{"fix-rate":{"title":"Fix rate","from":"repairs","max":30,"why":"Rework"},"lead":{"title":"Lead","from":"to-land","max":12,"why":"Wait"}}}`
	lim, err = ParseLimits([]byte(wrapped))
	if err != nil {
		t.Fatal(err)
	}
	if len(lim) != 2 || lim["fix-rate"].From != FromRepairs || lim["lead"].From != FromToLand {
		t.Fatalf("limits wrapper = %+v", lim)
	}

	empty := `{}`
	lim, err = ParseLimits([]byte(empty))
	if err != nil || len(lim) != 0 {
		t.Fatalf("empty object: lim=%v err=%v", lim, err)
	}
	if probs := ValidateLimits([]byte(doc)); len(probs) != 0 {
		t.Fatalf("ValidateLimits valid = %v", probs)
	}
}

func TestInferFromID(t *testing.T) {
	cases := map[string]string{
		"shipped-floor": FromShipped,
		"repair-share":  FromRepairs,
		"taken-back":    FromTakenBack,
		"reverts":       FromTakenBack,
		"lead-time":     FromToLand,
		"to-land":       FromToLand,
		"unrelated":     "",
	}
	for id, want := range cases {
		if got := inferFromID(id); got != want {
			t.Errorf("inferFromID(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestParseLimitsProblems(t *testing.T) {
	cases := []struct {
		name string
		doc  string
		want []string
	}{
		{"invalid json", `{"watch":`, []string{"invalid JSON"}},
		{"null top", `null`, []string{"must be a JSON object"}},
		{"array top", `[]`, []string{"invalid JSON"}},
		{"watch not object", `{"watch":[]}`, []string{`"watch" must be an object`}},
		{"limits not object", `{"limits":"no"}`, []string{`"limits" must be an object`}},
		{"entry not object", `{"watch":{"x":"no"}}`, []string{"x: must be an object"}},
		{"missing title", `{"watch":{"x":{"why":"W","from":"shipped","min":1}}}`, []string{`needs a "title"`}},
		{"blank title", `{"watch":{"x":{"title":"  ","why":"W","from":"shipped","min":1}}}`, []string{`needs a "title"`}},
		{"title not text", `{"watch":{"x":{"title":4,"why":"W","from":"shipped","min":1}}}`, []string{`needs a "title"`}},
		{"missing why", `{"watch":{"x":{"title":"X","from":"shipped","min":1}}}`, []string{`needs a "why"`}},
		{"blank why", `{"watch":{"x":{"title":"X","why":" ","from":"shipped","min":1}}}`, []string{`needs a "why"`}},
		{"neither min nor max", `{"watch":{"x":{"title":"X","why":"W","from":"shipped"}}}`, []string{`needs a "max" or a "min"`}},
		{"both min and max", `{"watch":{"x":{"title":"X","why":"W","from":"shipped","min":1,"max":2}}}`, []string{`needs a "max" or a "min"`}},
		{"min string", `{"watch":{"x":{"title":"X","why":"W","from":"shipped","min":"1"}}}`, []string{`"min" that is no number`}},
		{"max null", `{"watch":{"x":{"title":"X","why":"W","from":"shipped","max":null}}}`, []string{`"max" that is no number`}},
		{"bad from", `{"watch":{"x":{"title":"X","why":"W","from":"tickets","min":1}}}`, []string{`"from" that is none of`}},
		{"missing from unknown id", `{"watch":{"mystery":{"title":"X","why":"W","min":1}}}`, []string{`needs a "from"`}},
		{"from not text", `{"watch":{"x":{"title":"X","why":"W","from":7,"min":1}}}`, []string{`"from" that is not text`}},
		{"unit not text", `{"watch":{"x":{"title":"X","why":"W","from":"shipped","min":1,"unit":3}}}`, []string{`"unit" that is not text`}},
		{"hours zero", `{"watch":{"x":{"title":"X","why":"W","from":"shipped","min":1,"hours":0}}}`, []string{`"hours" that is no number above 0`}},
		{"hours negative", `{"watch":{"x":{"title":"X","why":"W","from":"shipped","min":1,"hours":-2}}}`, []string{`"hours" that is no number above 0`}},
		{"hours string", `{"watch":{"x":{"title":"X","why":"W","from":"shipped","min":1,"hours":"2"}}}`, []string{`"hours" that is no number above 0`}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := ParseLimits([]byte(c.doc))
			if err == nil {
				t.Fatal("expected error")
			}
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q missing %q", err, w)
				}
			}
			probs := ValidateLimits([]byte(c.doc))
			if len(probs) == 0 {
				t.Fatal("ValidateLimits returned no problems")
			}
		})
	}
}

func TestValidateLimitsReportsAllProblems(t *testing.T) {
	doc := `{"watch":{
  "x": {},
  "y": {"title":"Y","why":"W","from":"shipped","min":1,"max":2},
  "z": {"title":"Z","why":"W","from":"shipped","min":"no"}
}}`
	probs := ValidateLimits([]byte(doc))
	joined := strings.Join(probs, "\n")
	for _, want := range []string{"x: needs", "y: needs", "z: has"} {
		if !strings.Contains(joined, want) {
			t.Errorf("problems missing %q:\n%s", want, joined)
		}
	}
	if len(probs) < 5 {
		t.Fatalf("expected every problem, got %d: %v", len(probs), probs)
	}
	if _, err := ParseLimits([]byte(doc)); err == nil || !strings.Contains(err.Error(), "x:") {
		t.Fatalf("ParseLimits error = %v", err)
	}
}

func TestLoadLimitsBoundsAndFileTypes(t *testing.T) {
	dir := t.TempDir()
	validPath := filepath.Join(dir, "limits.json")
	valid := `{"shipped":{"title":"Ship","why":"Because","from":"shipped","min":1}}`
	if err := os.WriteFile(validPath, []byte(valid), 0o644); err != nil {
		t.Fatal(err)
	}
	lim, err := LoadLimits(validPath)
	if err != nil || len(lim) != 1 {
		t.Fatalf("LoadLimits valid: lim=%v err=%v", lim, err)
	}
	if probs := ValidateLimitsFile(validPath); len(probs) != 0 {
		t.Fatalf("ValidateLimitsFile valid = %v", probs)
	}
	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte(`{"watch":{"x":{}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if probs := ValidateLimitsFile(badPath); len(probs) == 0 {
		t.Fatal("ValidateLimitsFile bad returned none")
	}
	if _, err := LoadLimits(filepath.Join(dir, "missing.json")); err == nil {
		t.Fatal("missing file should fail")
	}
	if _, err := LoadLimits(dir); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("directory should fail as non-regular: %v", err)
	}
	bigPath := filepath.Join(dir, "big.json")
	if err := os.WriteFile(bigPath, []byte(strings.Repeat(" ", MaxLimitsBytes+1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadLimits(bigPath); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("oversized file error = %v", err)
	}
}

func TestLoadOpenFactoryLimitsShapes(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) string {
		p := filepath.Join(dir, "of.json")
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if lim, has, err := loadOpenFactoryLimits(write(`{"answers":{"x":1}}`)); err != nil || has || lim != nil {
		t.Fatalf("no watch: lim=%v has=%v err=%v", lim, has, err)
	}
	if lim, has, err := loadOpenFactoryLimits(write(`not json`)); err != nil || has || lim != nil {
		t.Fatalf("malformed should be ignored as limits: lim=%v has=%v err=%v", lim, has, err)
	}
	if lim, has, err := loadOpenFactoryLimits(write(`{"watch":[]}`)); err == nil || !has || lim != nil {
		t.Fatalf("bad watch: lim=%v has=%v err=%v", lim, has, err)
	}
	p := write(`{"watch":{"taken-back":{"title":"Taken back","from":"taken-back","max":2,"why":"Should stick"}}}`)
	lim, has, err := loadOpenFactoryLimits(p)
	if err != nil || !has || len(lim) != 1 || lim["taken-back"].From != FromTakenBack {
		t.Fatalf("valid watch: lim=%v has=%v err=%v", lim, has, err)
	}
}

func TestEvaluateStatesOrderAndValues(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	limits := Limits{
		"repair":  {From: FromRepairs, Title: "Repair share", Max: f(50), Unit: "%", Why: "Rework"},
		"revert":  {From: FromTakenBack, Title: "Taken back", Max: f(1), Why: "Should stick"},
		"shipped": {From: FromShipped, Title: "Shipped", Min: f(5), Why: "Flow"},
		"lead":    {From: FromToLand, Title: "Lead", Max: f(24), Unit: "h", Why: "Speed"},
		"ok":      {From: FromShipped, Title: "At least one", Min: f(1), Why: "Baseline"},
	}
	rep := Report{
		GeneratedAt: "2026-01-08T12:00:00Z",
		Now: Week{
			Shipped: 4, Timed: 4, Repairs: 3, Reverts: 2, Hours: f(30),
			RepairPct: f(75),
		},
	}
	out := Evaluate(rep, limits)
	if len(out) != 5 {
		t.Fatalf("len = %d, want 5", len(out))
	}
	wantOrder := []string{"lead", "repair", "revert", "shipped", "ok"}
	for i, id := range wantOrder {
		if out[i].ID != id {
			t.Fatalf("order = %v, want %v", []string{out[0].ID, out[1].ID, out[2].ID, out[3].ID, out[4].ID}, wantOrder)
		}
	}
	byID := map[string]LimitResult{}
	for _, l := range out {
		byID[l.ID] = l
	}
	wantVals := map[string]float64{"lead": 30, "repair": 75, "revert": 2, "shipped": 4, "ok": 4}
	for id, v := range wantVals {
		l := byID[id]
		if l.Value == nil || *l.Value != v {
			t.Errorf("%s value = %v, want %v", id, l.Value, v)
		}
		if l.State != StateOver && id != "ok" {
			t.Errorf("%s state = %q, want over", id, l.State)
		}
	}
	if byID["ok"].State != StateOK || byID["ok"].At != rep.GeneratedAt {
		t.Fatalf("ok = %+v", byID["ok"])
	}
	if byID["lead"].Unit != "h" || byID["lead"].Note == "" {
		t.Fatalf("lead = %+v", byID["lead"])
	}
	if !strings.Contains(byID["revert"].Note, "2 changes taken back") {
		t.Fatalf("revert note = %+v", byID["revert"])
	}
}

func TestEvaluateNoneFewAndEmpty(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	limits := Limits{
		"repairs": {From: FromRepairs, Title: "Repair share", Max: f(50), Why: "Rework"},
		"lead":    {From: FromToLand, Title: "Lead", Max: f(24), Why: "Speed"},
		"reverts": {From: FromTakenBack, Title: "Reverts", Max: f(0), Why: "Stick"},
		"shipped": {From: FromShipped, Title: "Shipped", Min: f(0), Why: "Baseline"},
	}
	zero := Report{GeneratedAt: "2026-01-08T12:00:00Z"}
	out := Evaluate(zero, limits)
	byID := map[string]LimitResult{}
	for _, l := range out {
		byID[l.ID] = l
	}
	if byID["repairs"].State != StateNone || byID["repairs"].Value != nil {
		t.Errorf("repairs with no shipped = %+v, want none/nil", byID["repairs"])
	}
	if byID["lead"].State != StateNone || byID["lead"].Value != nil {
		t.Errorf("lead with no timed = %+v, want none/nil", byID["lead"])
	}
	if byID["reverts"].State != StateOK || *byID["reverts"].Value != 0 {
		t.Errorf("reverts zero = %+v, want ok/0", byID["reverts"])
	}
	if byID["shipped"].State != StateOK || *byID["shipped"].Value != 0 {
		t.Errorf("shipped floor 0 = %+v, want ok/0", byID["shipped"])
	}

	partial := Report{
		Partial:     true,
		GeneratedAt: "2026-01-08T12:00:00Z",
		Now:         Week{Shipped: 4, Timed: 2, Repairs: 1, Reverts: 1, Hours: f(5)},
	}
	out = Evaluate(partial, limits)
	for _, l := range out {
		if l.State != StateFew {
			t.Errorf("partial %s = %+v, want few", l.ID, l)
		}
	}

	if empty := Evaluate(zero, nil); empty == nil || len(empty) != 0 {
		t.Fatalf("nil limits = %#v, want non-nil empty slice", empty)
	}
}

func TestRegressions(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	mk := func(beforeS, nowS int, beforeH, nowH *float64) Report {
		return Report{
			Before: Week{Shipped: beforeS, Timed: beforeS, Hours: beforeH},
			Now:    Week{Shipped: nowS, Timed: nowS, Hours: nowH},
		}
	}
	alerts := regressions(mk(10, 5, f(10), f(20)))
	if len(alerts) != 2 {
		t.Fatalf("alerts = %+v, want slowdown and longer", alerts)
	}
	if alerts[0].Kind != AlertShippedDrop || alerts[0].Now != 5 || alerts[0].Before != 10 {
		t.Errorf("drop alert = %+v", alerts[0])
	}
	if alerts[1].Kind != AlertLeadTimeRegression || alerts[1].Now != 20 || alerts[1].Before != 10 {
		t.Errorf("lead alert = %+v", alerts[1])
	}
	if got := regressions(mk(10, 6, f(10), f(10))); len(got) != 0 {
		t.Errorf("6 vs 10 should not drop below 60%%: %+v", got)
	}
	if got := regressions(mk(4, 0, f(10), f(10))); len(got) != 0 {
		t.Errorf("before week under 5 should not alert: %+v", got)
	}
	if got := regressions(mk(10, 10, f(10), f(14))); len(got) != 0 {
		t.Errorf("14h vs 10h is under 50%%: %+v", got)
	}
	if got := regressions(mk(10, 10, f(10), f(15))); len(got) != 0 {
		t.Errorf("15h vs 10h is not over 50%%: %+v", got)
	}
	if got := regressions(mk(10, 10, f(10), f(16))); len(got) != 1 || got[0].Kind != AlertLeadTimeRegression {
		t.Errorf("16h vs 10h should alert: %+v", got)
	}
	if got := regressions(mk(2, 2, f(10), f(20))); len(got) != 0 {
		t.Errorf("lead time with under 5 shipped should not alert: %+v", got)
	}
	partial := mk(10, 4, f(10), f(20))
	partial.Partial = true
	if got := regressions(partial); len(got) != 0 {
		t.Errorf("partial should never alert: %+v", got)
	}
}

func TestWeekOfMedianAndRatios(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	changes := []change{
		{ago: 1, took: f(10)},
		{ago: 2, took: f(30)},
		{ago: 3, took: f(20), repair: true},
		{ago: 8, repair: true},
		{ago: 15, took: f(99)}, // outside both windows
	}
	week := weekOf(changes, func(ago float64) bool { return ago >= 0 && ago < WindowDays })
	if week.Shipped != 3 || week.Timed != 3 || week.Hours == nil || *week.Hours != 20 || week.Repairs != 1 || week.RepairPct == nil || math.Abs(*week.RepairPct-100.0/3.0) > 1e-9 {
		t.Fatalf("now week = %+v", week)
	}
	even := weekOf([]change{{ago: 1, took: f(10)}, {ago: 2, took: f(20)}}, func(float64) bool { return true })
	if even.Hours == nil || *even.Hours != 15 {
		t.Fatalf("even median = %v, want 15", even.Hours)
	}
	empty := weekOf(nil, func(float64) bool { return true })
	if empty.Hours != nil || empty.RepairPct != nil {
		t.Fatalf("empty week = %+v, want nil median/pct", empty)
	}
}

func TestWithUnit(t *testing.T) {
	cases := []struct {
		n    float64
		unit string
		want string
	}{
		{50, "%", "50%"},
		{24.333, "h", "24.3 h"},
		{2, "", "2"},
		{1.25, "days", "1.3 days"},
	}
	for _, c := range cases {
		if got := WithUnit(c.n, c.unit); got != c.want {
			t.Errorf("WithUnit(%v, %q) = %q, want %q", c.n, c.unit, got, c.want)
		}
	}
}
