package probes

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strings"
)

const (
	// SchemaCardV1 identifies the v1 constrained JSON-render card payload
	// emitted by custom rex-probes plugins for native SwiftUI and Bubbletea TUI rendering.
	SchemaCardV1 = "abacus.card.v1"

	// Card structural and action safety bounds.
	MaxCardDepth       = 4
	MaxCardBlocks      = 128
	MaxCardActions     = 16
	MaxKVItems         = 64
	MaxTableColumns    = 16
	MaxTableRows       = 200
	MaxSparklinePoints = 256
	MaxActionLabelLen  = 120
	MaxActionURLLen    = 2048
	MaxActionCopyLen   = 4096
	MaxActionTargetLen = 128
)

// CardBlockType enumerates the 8 constrained render primitives of abacus.card.v1.
type CardBlockType string

const (
	BlockSection   CardBlockType = "section"
	BlockStat      CardBlockType = "stat"
	BlockProgress  CardBlockType = "progress"
	BlockBadge     CardBlockType = "badge"
	BlockKVList    CardBlockType = "kv_list"
	BlockTable     CardBlockType = "table"
	BlockSparkline CardBlockType = "sparkline"
	BlockAction    CardBlockType = "action"
)

// CardActionKind enumerates the closed set of sandbox-safe action kinds.
type CardActionKind string

const (
	ActionOpenURL    CardActionKind = "open_url"
	ActionCopy       CardActionKind = "copy"
	ActionRefresh    CardActionKind = "refresh"
	ActionPigeonCall CardActionKind = "pigeon_call"
	ActionRexFocus   CardActionKind = "rex_focus"
)

// TableAlign enumerates column text alignments in a table block.
type TableAlign string

const (
	AlignLeft   TableAlign = "left"
	AlignCenter TableAlign = "center"
	AlignRight  TableAlign = "right"
)

var (
	pigeonMachineRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)
	pigeonActionRE  = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)
)

// CardPayload is the Go representation of docs/schema/v1/probe-card.schema.json.
type CardPayload struct {
	Schema      string         `json:"schema"`
	ID          string         `json:"id"`
	Title       string         `json:"title"`
	Subtitle    string         `json:"subtitle,omitempty"`
	Icon        string         `json:"icon,omitempty"`
	Tone        string         `json:"tone,omitempty"`
	Probe       string         `json:"probe,omitempty"`
	Source      string         `json:"source,omitempty"`
	Host        string         `json:"host,omitempty"`
	CollectedAt string         `json:"collected_at"`
	TTLSeconds  *int           `json:"ttl_seconds,omitempty"`
	Stale       bool           `json:"stale,omitempty"`
	Error       string         `json:"error,omitempty"`
	Blocks      []CardBlock    `json:"blocks"`
	Actions     []CardAction   `json:"actions,omitempty"`
	Meta        map[string]any `json:"meta,omitempty"`
}

// CardBlock is one discriminated render primitive in a CardPayload.
type CardBlock struct {
	Type        CardBlockType  `json:"type"`
	ID          string         `json:"id,omitempty"`
	Title       string         `json:"title,omitempty"`
	Subtitle    string         `json:"subtitle,omitempty"`
	Label       string         `json:"label,omitempty"`
	Value       string         `json:"value,omitempty"`
	Text        string         `json:"text,omitempty"`
	Unit        string         `json:"unit,omitempty"`
	Delta       string         `json:"delta,omitempty"`
	Display     string         `json:"display,omitempty"`
	Hint        string         `json:"hint,omitempty"`
	Icon        string         `json:"icon,omitempty"`
	Tone        string         `json:"tone,omitempty"`
	Collapsible bool           `json:"collapsible,omitempty"`
	Collapsed   bool           `json:"collapsed,omitempty"`
	Progress    *float64       `json:"progress,omitempty"`
	Min         *float64       `json:"min,omitempty"`
	Max         *float64       `json:"max,omitempty"`
	Blocks      []CardBlock    `json:"blocks,omitempty"`
	Items       []KVItem       `json:"items,omitempty"`
	Columns     []TableColumn  `json:"columns,omitempty"`
	Rows        [][]string     `json:"rows,omitempty"`
	Values      []float64      `json:"values,omitempty"`
	Action      *CardAction    `json:"action,omitempty"`
	Meta        map[string]any `json:"meta,omitempty"`
}

// KVItem is one key-value pair inside a kv_list block.
type KVItem struct {
	Key      string         `json:"key"`
	Value    string         `json:"value"`
	Tone     string         `json:"tone,omitempty"`
	Copyable bool           `json:"copyable,omitempty"`
	Meta     map[string]any `json:"meta,omitempty"`
}

// TableColumn defines one column header in a table block.
type TableColumn struct {
	Key   string     `json:"key,omitempty"`
	Label string     `json:"label"`
	Align TableAlign `json:"align,omitempty"`
}

// CardAction is a declarative, sandbox-safe action attached to a card or action block.
type CardAction struct {
	Kind    CardActionKind `json:"kind"`
	Label   string         `json:"label"`
	Icon    string         `json:"icon,omitempty"`
	Tone    string         `json:"tone,omitempty"`
	Confirm bool           `json:"confirm,omitempty"`
	URL     string         `json:"url,omitempty"`
	Value   string         `json:"value,omitempty"`
	Target  string         `json:"target,omitempty"`
	Machine string         `json:"machine,omitempty"`
	Action  string         `json:"action,omitempty"`
	Args    map[string]any `json:"args,omitempty"`
	Meta    map[string]any `json:"meta,omitempty"`
}

// DecodeCard parses and validates an abacus.card.v1 JSON payload (capped at 1 MiB).
// Unknown fields are ignored to preserve forward compatibility with additive producers.
func DecodeCard(data []byte) (CardPayload, error) {
	if err := checkPayloadSize(data); err != nil {
		return CardPayload{}, err
	}
	var c CardPayload
	if err := json.Unmarshal(data, &c); err != nil {
		return CardPayload{}, fmt.Errorf("decode card probe: %w", err)
	}
	if err := c.Validate(); err != nil {
		return CardPayload{}, err
	}
	return c, nil
}

// DecodeCards parses and validates a JSON array of abacus.card.v1 payloads (capped at 1 MiB).
func DecodeCards(data []byte) ([]CardPayload, error) {
	if err := checkPayloadSize(data); err != nil {
		return nil, err
	}
	var cards []CardPayload
	if err := json.Unmarshal(data, &cards); err != nil {
		return nil, fmt.Errorf("decode card deck probe: %w", err)
	}
	for i := range cards {
		if err := cards[i].Validate(); err != nil {
			return nil, fmt.Errorf("cards[%d]: %w", i, err)
		}
	}
	return cards, nil
}

// Validate checks required envelope fields, all 8 primitive constraints,
// structural nesting/count caps, and action safety bounds.
func (c CardPayload) Validate() error {
	if c.Schema != SchemaCardV1 {
		return fmt.Errorf("card probe schema must be %q, got %q", SchemaCardV1, c.Schema)
	}
	if strings.TrimSpace(c.ID) == "" {
		return errors.New("card probe missing required id")
	}
	if hasControlChar(c.ID) {
		return errors.New("card probe id must not contain control characters")
	}
	if strings.TrimSpace(c.Title) == "" {
		return errors.New("card probe missing required title")
	}
	if err := validateRFC3339("collected_at", c.CollectedAt, true); err != nil {
		return err
	}
	if c.TTLSeconds != nil && *c.TTLSeconds < 0 {
		return fmt.Errorf("ttl_seconds must be >= 0, got %d", *c.TTLSeconds)
	}
	if c.Blocks == nil {
		return errors.New("card probe missing required blocks array")
	}

	var totalBlocks, totalActions int
	if err := validateCardBlocks(c.Blocks, "blocks", 1, &totalBlocks, &totalActions); err != nil {
		return err
	}
	for i, act := range c.Actions {
		totalActions++
		if totalActions > MaxCardActions {
			return fmt.Errorf("card probe exceeds max %d actions", MaxCardActions)
		}
		if err := validateCardAction(act, fmt.Sprintf("actions[%d]", i)); err != nil {
			return err
		}
	}
	return nil
}

func validateCardBlocks(blocks []CardBlock, prefix string, depth int, totalBlocks, totalActions *int) error {
	if depth > MaxCardDepth {
		return fmt.Errorf("%s exceeds max nesting depth %d", prefix, MaxCardDepth)
	}
	for i, b := range blocks {
		*totalBlocks++
		if *totalBlocks > MaxCardBlocks {
			return fmt.Errorf("card probe exceeds max %d total blocks", MaxCardBlocks)
		}
		path := fmt.Sprintf("%s[%d]", prefix, i)
		if err := validateCardBlock(b, path, depth, totalBlocks, totalActions); err != nil {
			return err
		}
	}
	return nil
}

func validateCardBlock(b CardBlock, path string, depth int, totalBlocks, totalActions *int) error {
	switch b.Type {
	case BlockSection:
		if strings.TrimSpace(b.Title) == "" {
			return fmt.Errorf("%s (section): missing required title", path)
		}
		if b.Blocks == nil {
			return fmt.Errorf("%s (section): missing required blocks array", path)
		}
		return validateCardBlocks(b.Blocks, path+".blocks", depth+1, totalBlocks, totalActions)

	case BlockStat:
		if strings.TrimSpace(b.Label) == "" {
			return fmt.Errorf("%s (stat): missing required label", path)
		}
		if strings.TrimSpace(b.Value) == "" {
			return fmt.Errorf("%s (stat): missing required value", path)
		}
		return nil

	case BlockProgress:
		if strings.TrimSpace(b.Label) == "" {
			return fmt.Errorf("%s (progress): missing required label", path)
		}
		if b.Progress == nil {
			return fmt.Errorf("%s (progress): missing required progress value", path)
		}
		if err := validateNonNegFloat(path+".progress", b.Progress); err != nil {
			return err
		}
		if b.Max != nil {
			if !isFinite(*b.Max) || *b.Max <= 0 {
				return fmt.Errorf("%s.max must be a finite number > 0, got %v", path, *b.Max)
			}
		}
		return nil

	case BlockBadge:
		if strings.TrimSpace(b.Label) == "" {
			return fmt.Errorf("%s (badge): missing required label", path)
		}
		return nil

	case BlockKVList:
		if b.Items == nil {
			return fmt.Errorf("%s (kv_list): missing required items array", path)
		}
		if len(b.Items) > MaxKVItems {
			return fmt.Errorf("%s (kv_list): %d items exceeds max %d", path, len(b.Items), MaxKVItems)
		}
		for i, item := range b.Items {
			if strings.TrimSpace(item.Key) == "" {
				return fmt.Errorf("%s.items[%d]: missing required key", path, i)
			}
		}
		return nil

	case BlockTable:
		if len(b.Columns) == 0 {
			return fmt.Errorf("%s (table): missing required columns", path)
		}
		if len(b.Columns) > MaxTableColumns {
			return fmt.Errorf("%s (table): %d columns exceeds max %d", path, len(b.Columns), MaxTableColumns)
		}
		for i, col := range b.Columns {
			if strings.TrimSpace(col.Label) == "" {
				return fmt.Errorf("%s.columns[%d]: missing required label", path, i)
			}
			if col.Align != "" && col.Align != AlignLeft && col.Align != AlignCenter && col.Align != AlignRight {
				return fmt.Errorf("%s.columns[%d].align invalid %q", path, i, col.Align)
			}
		}
		if b.Rows == nil {
			return fmt.Errorf("%s (table): missing required rows array", path)
		}
		if len(b.Rows) > MaxTableRows {
			return fmt.Errorf("%s (table): %d rows exceeds max %d", path, len(b.Rows), MaxTableRows)
		}
		for i, row := range b.Rows {
			if len(row) != len(b.Columns) {
				return fmt.Errorf("%s.rows[%d]: has %d cells, want %d", path, i, len(row), len(b.Columns))
			}
		}
		return nil

	case BlockSparkline:
		if len(b.Values) == 0 {
			return fmt.Errorf("%s (sparkline): missing required values", path)
		}
		if len(b.Values) > MaxSparklinePoints {
			return fmt.Errorf("%s (sparkline): %d points exceeds max %d", path, len(b.Values), MaxSparklinePoints)
		}
		for i, v := range b.Values {
			if !isFinite(v) {
				return fmt.Errorf("%s.values[%d]: must be finite, got %v", path, i, v)
			}
		}
		if b.Min != nil && !isFinite(*b.Min) {
			return fmt.Errorf("%s.min: must be finite, got %v", path, *b.Min)
		}
		if b.Max != nil && !isFinite(*b.Max) {
			return fmt.Errorf("%s.max: must be finite, got %v", path, *b.Max)
		}
		if b.Min != nil && b.Max != nil && *b.Min > *b.Max {
			return fmt.Errorf("%s: min (%v) must be <= max (%v)", path, *b.Min, *b.Max)
		}
		return nil

	case BlockAction:
		if b.Action == nil {
			return fmt.Errorf("%s (action): missing required action object", path)
		}
		*totalActions++
		if *totalActions > MaxCardActions {
			return fmt.Errorf("card probe exceeds max %d actions", MaxCardActions)
		}
		return validateCardAction(*b.Action, path+".action")

	default:
		return fmt.Errorf("%s: unsupported block type %q", path, b.Type)
	}
}

func validateCardAction(a CardAction, path string) error {
	if strings.TrimSpace(a.Label) == "" {
		return fmt.Errorf("%s: missing required label", path)
	}
	if len(a.Label) > MaxActionLabelLen {
		return fmt.Errorf("%s.label exceeds max length %d", path, MaxActionLabelLen)
	}
	if hasControlChar(a.Label) {
		return fmt.Errorf("%s.label must not contain control characters", path)
	}
	switch a.Kind {
	case ActionOpenURL:
		return validateSafeHTTPURL(a.URL, path+".url")

	case ActionCopy:
		if a.Value == "" {
			return fmt.Errorf("%s (copy): missing required value", path)
		}
		if len(a.Value) > MaxActionCopyLen {
			return fmt.Errorf("%s.value exceeds max length %d", path, MaxActionCopyLen)
		}
		return nil

	case ActionRefresh:
		if a.Target != "" {
			if err := validateSafeToken(a.Target, path+".target", MaxActionTargetLen); err != nil {
				return err
			}
		}
		return nil

	case ActionPigeonCall:
		if !pigeonMachineRE.MatchString(a.Machine) {
			return fmt.Errorf("%s (pigeon_call): invalid machine %q", path, a.Machine)
		}
		if !pigeonActionRE.MatchString(a.Action) {
			return fmt.Errorf("%s (pigeon_call): invalid action %q", path, a.Action)
		}
		if a.Action == "shell" {
			return fmt.Errorf("%s (pigeon_call): raw shell actions are forbidden in cards", path)
		}
		return nil

	case ActionRexFocus:
		if strings.TrimSpace(a.Target) == "" {
			return fmt.Errorf("%s (rex_focus): missing required target", path)
		}
		return validateSafeToken(a.Target, path+".target", MaxActionTargetLen)

	default:
		return fmt.Errorf("%s: unsupported action kind %q", path, a.Kind)
	}
}

func validateSafeHTTPURL(raw, path string) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("%s: missing required url", path)
	}
	if len(raw) > MaxActionURLLen {
		return fmt.Errorf("%s exceeds max length %d", path, MaxActionURLLen)
	}
	if hasControlChar(raw) {
		return fmt.Errorf("%s must not contain control characters", path)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%s: invalid url: %w", path, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return fmt.Errorf("%s: scheme %q not allowed (must be http or https)", path, u.Scheme)
	}
	if u.Host == "" {
		return fmt.Errorf("%s: missing host", path)
	}
	if u.User != nil {
		return fmt.Errorf("%s: embedded credentials are forbidden", path)
	}
	return nil
}

func validateSafeToken(val, path string, maxLen int) error {
	if len(val) > maxLen {
		return fmt.Errorf("%s exceeds max length %d", path, maxLen)
	}
	if strings.HasPrefix(val, "-") {
		return fmt.Errorf("%s must not start with '-'", path)
	}
	if hasControlChar(val) || strings.ContainsAny(val, " \t") {
		return fmt.Errorf("%s must not contain whitespace or control characters", path)
	}
	return nil
}

func hasControlChar(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
