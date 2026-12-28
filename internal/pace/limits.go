package pace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strings"
)

// Canonical metric names a limit can read from Git history.
const (
	FromShipped   = "shipped"
	FromToLand    = "to-land"
	FromRepairs   = "repairs"
	FromTakenBack = "taken-back"
)

// MaxLimitsBytes bounds a limits file so a hostile or mistaken path cannot make the command read
// forever.
const MaxLimitsBytes = 1 << 20

// Limit is one threshold from a plain-file limits.json. Exactly one of Min and Max is set. From is
// one of the From* constants after ParseLimits normalizes aliases.
type Limit struct {
	ID    string   `json:"id,omitempty"`
	From  string   `json:"from,omitempty"`
	Title string   `json:"title"`
	Min   *float64 `json:"min,omitempty"`
	Max   *float64 `json:"max,omitempty"`
	Unit  string   `json:"unit,omitempty"`
	Why   string   `json:"why"`
	Hours *float64 `json:"hours,omitempty"`
}

// Limits is the map of limit id to threshold as read from a plain-file limits.json or the watch
// section of .openfactory.json.
type Limits map[string]Limit

var countedFrom = []string{FromShipped, FromToLand, FromRepairs, FromTakenBack}

func normalizeFrom(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "shipped", "ship", "changes", "commits":
		return FromShipped
	case "to-land", "to_land", "toland", "lead-time", "lead_time", "leadtime", "hours":
		return FromToLand
	case "repairs", "repair":
		return FromRepairs
	case "taken-back", "taken_back", "takenback", "reverts", "revert", "undone":
		return FromTakenBack
	}
	return ""
}

// inferFromID lets a limit omit "from" when its id already names the metric, such as
// "shipped-floor" or "repair-share".
func inferFromID(id string) string {
	s := strings.ToLower(strings.TrimSpace(id))
	if f := normalizeFrom(s); f != "" {
		return f
	}
	switch {
	case strings.Contains(s, "taken"), strings.Contains(s, "revert"), strings.Contains(s, "undone"):
		return FromTakenBack
	case strings.Contains(s, "repair"):
		return FromRepairs
	case strings.Contains(s, "lead"), strings.Contains(s, "land"), strings.Contains(s, "hour"):
		return FromToLand
	case strings.Contains(s, "ship"), strings.Contains(s, "commit"), strings.Contains(s, "change"):
		return FromShipped
	}
	return ""
}

// ParseLimits reads a plain-file limits document. The thresholds may be at the top level, under
// "limits", or under "watch" (the shape used by .openfactory.json). Every entry must name what is
// measured ("title"), why it matters ("why"), one numeric min or max, and a recognised "from".
func ParseLimits(data []byte) (Limits, error) {
	lim, problems := parseLimits(data)
	if len(problems) > 0 {
		return nil, errors.New("limits: " + strings.Join(problems, "; "))
	}
	return lim, nil
}

// ValidateLimits returns the problems in a limits document, empty when it is valid. A doctor row
// can show every problem instead of only the first.
func ValidateLimits(data []byte) []string {
	_, problems := parseLimits(data)
	return problems
}

// LoadLimits reads and validates a limits file, refusing anything that is not a bounded regular
// file.
func LoadLimits(path string) (Limits, error) {
	data, err := readBoundedFile(path, MaxLimitsBytes)
	if err != nil {
		return nil, fmt.Errorf("limits: %w", err)
	}
	return ParseLimits(data)
}

// ValidateLimitsFile returns the problems in a limits file, including an unreadable or oversized
// file. An empty slice means the file is valid.
func ValidateLimitsFile(path string) []string {
	data, err := readBoundedFile(path, MaxLimitsBytes)
	if err != nil {
		return []string{err.Error()}
	}
	return ValidateLimits(data)
}

func readBoundedFile(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if fi.Size() > maxBytes {
		return nil, fmt.Errorf("%s is too large (%d bytes, limit %d)", path, fi.Size(), maxBytes)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > maxBytes {
		return nil, fmt.Errorf("%s is too large (limit %d bytes)", path, maxBytes)
	}
	return b, nil
}

func parseLimits(data []byte) (Limits, []string) {
	var top map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&top); err != nil {
		return nil, []string{"invalid JSON: " + err.Error()}
	}
	if top == nil {
		return nil, []string{"must be a JSON object"}
	}
	raw := top
	for _, key := range []string{"watch", "limits"} {
		if v, ok := top[key]; ok {
			var inner map[string]json.RawMessage
			if err := json.Unmarshal(v, &inner); err != nil || inner == nil {
				return nil, []string{fmt.Sprintf("%q must be an object of limits", key)}
			}
			raw = inner
			break
		}
	}
	ids := make([]string, 0, len(raw))
	for id := range raw {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make(Limits, len(raw))
	problems := []string{}
	for _, id := range ids {
		l, probs := parseLimit(id, raw[id])
		if len(probs) > 0 {
			problems = append(problems, probs...)
			continue
		}
		out[id] = l
	}
	if len(problems) > 0 {
		return nil, problems
	}
	return out, nil
}

func parseLimit(id string, raw json.RawMessage) (Limit, []string) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return Limit{}, []string{fmt.Sprintf("%s: must be an object", id)}
	}
	l := Limit{ID: id}
	var probs []string
	bad := func(format string, args ...any) {
		probs = append(probs, id+": "+fmt.Sprintf(format, args...))
	}
	title, ok, err := stringField(fields, "title")
	if err != nil || !ok || strings.TrimSpace(title) == "" {
		bad(`needs a "title" that says what is measured`)
	} else {
		l.Title = strings.TrimSpace(title)
	}
	why, ok, err := stringField(fields, "why")
	if err != nil || !ok || strings.TrimSpace(why) == "" {
		bad(`needs a "why": the harm it stands for`)
	} else {
		l.Why = strings.TrimSpace(why)
	}
	from, ok, err := stringField(fields, "from")
	if err != nil {
		bad(`has a "from" that is not text`)
	} else if ok && strings.TrimSpace(from) != "" {
		l.From = normalizeFrom(from)
		if l.From == "" {
			bad(`has a "from" that is none of %s`, strings.Join(countedFrom, ", "))
		}
	} else {
		l.From = inferFromID(id)
		if l.From == "" {
			bad(`needs a "from" that is one of %s`, strings.Join(countedFrom, ", "))
		}
	}
	min, minSet, minErr := numberField(fields, "min")
	max, maxSet, maxErr := numberField(fields, "max")
	if minErr != nil {
		bad(`has "min" that is no number`)
	}
	if maxErr != nil {
		bad(`has "max" that is no number`)
	}
	if minErr == nil && maxErr == nil {
		if minSet == maxSet { // neither or both
			bad(`needs a "max" or a "min", one of the two, as a number`)
		}
		l.Min, l.Max = min, max
	}
	unit, _, err := stringField(fields, "unit")
	if err != nil {
		bad(`has "unit" that is not text`)
	} else {
		l.Unit = unit
	}
	hours, hoursSet, hoursErr := numberField(fields, "hours")
	if hoursErr != nil || (hoursSet && !(hours != nil && *hours > 0)) {
		bad(`has "hours" that is no number above 0`)
	} else if hoursSet {
		l.Hours = hours
	}
	return l, probs
}

func stringField(fields map[string]json.RawMessage, key string) (string, bool, error) {
	raw, ok := fields[key]
	if !ok {
		return "", false, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return "", true, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", true, err
	}
	return s, true, nil
}

func numberField(fields map[string]json.RawMessage, key string) (*float64, bool, error) {
	raw, ok := fields[key]
	if !ok {
		return nil, false, nil
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, true, err
	}
	num, ok := v.(json.Number)
	if !ok {
		return nil, true, fmt.Errorf("%s is not a number", key)
	}
	f, err := num.Float64()
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return nil, true, fmt.Errorf("%s is not a finite number", key)
	}
	return &f, true, nil
}

// loadOpenFactoryLimits reads the watch object of .openfactory.json when it has one. A file
// without "watch" is not a limits file (false, nil).
func loadOpenFactoryLimits(path string) (Limits, bool, error) {
	data, err := readBoundedFile(path, MaxLimitsBytes)
	if err != nil {
		return nil, false, err
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil || top == nil {
		return nil, false, nil // not a limits source; the doctor audit reports the broken contract
	}
	if _, ok := top["watch"]; !ok {
		return nil, false, nil
	}
	lim, err := ParseLimits(data)
	return lim, true, err
}
