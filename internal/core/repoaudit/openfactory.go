package repoaudit

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/andrew-bierman/abacus/internal/pace"
)

var standardOpenFactoryRows = map[string]bool{
	"upkeep": true, "tools": true, "principles": true, "instructions": true,
	"safety": true, "fresh-copy": true, "self-check": true, "second-review": true, "merge": true,
}

var expectIDRe = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
var dateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

type ofConfig struct {
	present       bool
	readIssue     *readIssue
	parseErr      string
	shapeProblems []string
	root          map[string]any
	answers       map[string]any
	expects       map[string]any
	hasAnswers    bool
	hasExpects    bool
	hasWatch      bool
}

func loadOFConfig(v *vault) ofConfig {
	var cfg ofConfig
	data, issue := v.read(".openfactory.json")
	if issue != nil {
		if issue.Code == "missing" {
			return cfg
		}
		cfg.present = true
		cfg.readIssue = issue
		return cfg
	}
	cfg.present = true
	val, err := decodeJSONDocument(data)
	if err != nil {
		cfg.parseErr = err.Error()
		return cfg
	}
	root, ok := asObject(val)
	if !ok {
		cfg.parseErr = "top level must be a JSON object"
		return cfg
	}
	cfg.root = root
	for _, k := range sortedKeys(root) {
		switch k {
		case "$schema", "answers", "watch", "goals", "expects":
		default:
			cfg.shapeProblems = append(cfg.shapeProblems, fmt.Sprintf("unknown field %q", cleanText(k)))
		}
	}
	if raw, ok := root["answers"]; ok {
		cfg.hasAnswers = true
		m, ok := asObject(raw)
		if !ok {
			cfg.shapeProblems = append(cfg.shapeProblems, "answers must be a JSON object")
		} else {
			cfg.answers = m
		}
	}
	if raw, ok := root["expects"]; ok {
		cfg.hasExpects = true
		m, ok := asObject(raw)
		if !ok {
			cfg.shapeProblems = append(cfg.shapeProblems, "expects must be a JSON object")
		} else {
			cfg.expects = m
		}
	}
	if _, ok := root["watch"]; ok {
		cfg.hasWatch = true
	}
	return cfg
}

func validateOFWatch(cfg ofConfig) []string {
	if !cfg.present || cfg.readIssue != nil || cfg.parseErr != "" || !cfg.hasWatch {
		return nil
	}
	raw := cfg.root["watch"]
	m, ok := asObject(raw)
	if !ok {
		return []string{"watch must be a JSON object"}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return []string{"watch could not be read as limits"}
	}
	return pace.ValidateLimits(b)
}

func validateAnswers(cfg ofConfig, now time.Time) []string {
	if !cfg.present {
		return nil
	}
	if cfg.readIssue != nil {
		return []string{".openfactory.json: " + cfg.readIssue.Detail}
	}
	if cfg.parseErr != "" {
		return []string{".openfactory.json: " + cfg.parseErr}
	}
	problems := append([]string{}, cfg.shapeProblems...)
	if !cfg.hasAnswers || cfg.answers == nil {
		return problems
	}
	allowed := map[string]bool{}
	for k := range standardOpenFactoryRows {
		allowed[k] = true
	}
	for k := range cfg.expects {
		allowed[k] = true
	}
	now = effectiveNow(now)
	y, mo, d := now.Date()
	today := time.Date(y, mo, d, 0, 0, 0, 0, time.UTC)
	for _, id := range sortedKeys(cfg.answers) {
		raw := cfg.answers[id]
		prefix := "answer " + cleanText(id)
		if !expectIDRe.MatchString(id) || len(id) > 60 {
			problems = append(problems, prefix+": id is not a lowercase slug")
		}
		if !allowed[id] {
			problems = append(problems, prefix+": names no standard or custom row")
		}
		m, ok := asObject(raw)
		if !ok {
			problems = append(problems, prefix+": must be a JSON object")
			continue
		}
		yesRaw, hasYes := m["yes"]
		skipRaw, hasSkip := m["skip"]
		switch {
		case hasYes && hasSkip:
			problems = append(problems, prefix+": give either yes or skip, not both")
		case !hasYes && !hasSkip:
			problems = append(problems, prefix+": needs a yes or skip answer")
		default:
			key := "yes"
			v := yesRaw
			if hasSkip {
				key = "skip"
				v = skipRaw
			}
			s, ok := v.(string)
			if !ok {
				problems = append(problems, fmt.Sprintf("%s: %s must be a string", prefix, key))
			} else if utf8.RuneCountInString(strings.TrimSpace(s)) < 10 {
				problems = append(problems, fmt.Sprintf("%s: %s must be at least 10 characters", prefix, key))
			} else if utf8.RuneCountInString(s) > 1000 {
				problems = append(problems, fmt.Sprintf("%s: %s is too long", prefix, key))
			}
		}
		onRaw, hasOn := m["on"]
		if !hasOn {
			problems = append(problems, prefix+": on date is required")
			continue
		}
		onText, ok := onRaw.(string)
		if !ok || !dateRe.MatchString(onText) {
			problems = append(problems, prefix+": on must be a YYYY-MM-DD date")
			continue
		}
		on, err := time.Parse("2006-01-02", onText)
		if err != nil {
			problems = append(problems, prefix+": on is not a real calendar date")
			continue
		}
		on = time.Date(on.Year(), on.Month(), on.Day(), 0, 0, 0, 0, time.UTC)
		age := int(today.Sub(on) / (24 * time.Hour))
		if age < -1 {
			problems = append(problems, fmt.Sprintf("%s: on %s is in the future", prefix, onText))
		} else if age > 180 {
			problems = append(problems, fmt.Sprintf("%s: on %s is %d days old; answers expire after 180 days", prefix, onText, age))
		}
	}
	return problems
}

func validateExpects(cfg ofConfig, v *vault) []string {
	if !cfg.present {
		return nil
	}
	if cfg.readIssue != nil {
		return []string{".openfactory.json: " + cfg.readIssue.Detail}
	}
	if cfg.parseErr != "" {
		return []string{".openfactory.json: " + cfg.parseErr}
	}
	var problems []string
	for _, p := range cfg.shapeProblems {
		if strings.HasPrefix(p, "expects ") {
			problems = append(problems, p)
		}
	}
	if !cfg.hasExpects || cfg.expects == nil {
		return problems
	}
	if len(cfg.expects) > 50 {
		problems = append(problems, fmt.Sprintf("expects has %d entries; the maximum is 50", len(cfg.expects)))
	}
	for _, id := range sortedKeys(cfg.expects) {
		prefix := "expect " + cleanText(id)
		if !expectIDRe.MatchString(id) || len(id) > 60 {
			problems = append(problems, prefix+": id must be a lowercase slug of at most 60 characters")
		}
		if standardOpenFactoryRows[id] {
			problems = append(problems, prefix+": id collides with a standard row")
		}
		m, ok := asObject(cfg.expects[id])
		if !ok {
			problems = append(problems, prefix+": must be a JSON object")
			continue
		}
		for k := range m {
			switch k {
			case "station", "title", "why", "file", "says":
			default:
				problems = append(problems, fmt.Sprintf("%s: unknown field %q", prefix, cleanText(k)))
			}
		}
		station, ok := m["station"].(string)
		if !ok || (station != "find" && station != "build" && station != "check" && station != "ship") {
			problems = append(problems, prefix+": station must be one of find, build, check, ship")
		}
		for _, field := range []string{"title", "why", "file"} {
			s, ok := m[field].(string)
			if !ok || strings.TrimSpace(s) == "" {
				problems = append(problems, fmt.Sprintf("%s: %s must be a non-empty string", prefix, field))
			} else if utf8.RuneCountInString(s) > 300 {
				problems = append(problems, fmt.Sprintf("%s: %s is longer than 300 characters", prefix, field))
			}
		}
		file, _ := m["file"].(string)
		var fileData []byte
		var fileReadable bool
		if strings.TrimSpace(file) != "" {
			if _, ok := safeRel(file); !ok {
				problems = append(problems, prefix+": file must be a path inside the repository")
			} else if data, issue := v.read(file); issue != nil {
				problems = append(problems, fmt.Sprintf("%s: file %q: %s", prefix, cleanText(file), issue.Detail))
			} else {
				fileData = data
				fileReadable = true
			}
		}
		rawSays, hasSays := m["says"]
		if !hasSays {
			continue
		}
		var says []string
		switch s := rawSays.(type) {
		case string:
			says = []string{s}
		case []any:
			if len(s) < 1 || len(s) > 10 {
				problems = append(problems, prefix+": says must have between 1 and 10 strings")
			}
			for _, item := range s {
				str, ok := item.(string)
				if !ok {
					problems = append(problems, prefix+": says entries must be strings")
					continue
				}
				says = append(says, str)
			}
		default:
			problems = append(problems, prefix+": says must be a string or a list of strings")
		}
		if len(says) == 0 && rawSays != nil {
			// A malformed says was already reported above.
		}
		for _, say := range says {
			if strings.TrimSpace(say) == "" {
				problems = append(problems, prefix+": says cannot be empty")
			} else if utf8.RuneCountInString(say) > 300 {
				problems = append(problems, prefix+": says text is longer than 300 characters")
			}
		}
		if fileReadable && strings.TrimSpace(file) != "" {
			haystack := collapseSpace(string(fileData))
			for _, say := range says {
				needle := collapseSpace(say)
				if needle != "" && !strings.Contains(haystack, needle) {
					problems = append(problems, fmt.Sprintf("%s: says text %q not found in %q", prefix, cleanText(say), cleanText(file)))
				}
			}
		}
	}
	return problems
}

func collapseSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
