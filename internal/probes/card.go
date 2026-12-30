package probes

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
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
	return decodeCardUnchecked(data)
}

func decodeCardUnchecked(data []byte) (CardPayload, error) {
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
	return decodeCardsUnchecked(data)
}

func decodeCardsUnchecked(data []byte) ([]CardPayload, error) {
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
	if isBlank(c.ID) {
		return errors.New("card probe missing required id")
	}
	if hasControlChar(c.ID) {
		return errors.New("card probe id must not contain control characters")
	}
	if isBlank(c.Title) {
		return errors.New("card probe missing required title")
	}
	if !isValidRFC3339(c.CollectedAt) {
		if err := validateRFC3339("collected_at", c.CollectedAt, true); err != nil {
			return err
		}
	}
	if c.TTLSeconds != nil && *c.TTLSeconds < 0 {
		return fmt.Errorf("ttl_seconds must be >= 0, got %d", *c.TTLSeconds)
	}
	if c.Blocks == nil {
		return errors.New("card probe missing required blocks array")
	}

	var totalBlocks, totalActions int
	var path [MaxCardDepth]int
	if err := validateCardBlocks(c.Blocks, &path, 1, &totalBlocks, &totalActions); err != nil {
		return err
	}
	for i := range c.Actions {
		totalActions++
		if totalActions > MaxCardActions {
			return fmt.Errorf("card probe exceeds max %d actions", MaxCardActions)
		}
		if err := validateCardAction(&c.Actions[i], nil, 0, i); err != nil {
			return err
		}
	}
	return nil
}

func formatBlockPath(path *[MaxCardDepth]int, depth int) string {
	if depth <= 0 || path == nil {
		return "blocks"
	}
	var b strings.Builder
	b.Grow(depth * 11)
	for i := 0; i < depth; i++ {
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString("blocks[")
		b.WriteString(strconv.Itoa(path[i]))
		b.WriteByte(']')
	}
	return b.String()
}

func formatActionPath(blockPath *[MaxCardDepth]int, blockDepth, actionIdx int) string {
	if blockPath != nil {
		return formatBlockPath(blockPath, blockDepth) + ".action"
	}
	return "actions[" + strconv.Itoa(actionIdx) + "]"
}

func validateCardBlocks(blocks []CardBlock, path *[MaxCardDepth]int, depth int, totalBlocks, totalActions *int) error {
	if depth > MaxCardDepth {
		return fmt.Errorf("%s.blocks exceeds max nesting depth %d", formatBlockPath(path, depth-1), MaxCardDepth)
	}
	for i := range blocks {
		*totalBlocks++
		if *totalBlocks > MaxCardBlocks {
			return fmt.Errorf("card probe exceeds max %d total blocks", MaxCardBlocks)
		}
		path[depth-1] = i
		if err := validateCardBlock(&blocks[i], path, depth, totalBlocks, totalActions); err != nil {
			return err
		}
	}
	return nil
}

func validateCardBlock(b *CardBlock, path *[MaxCardDepth]int, depth int, totalBlocks, totalActions *int) error {
	switch b.Type {
	case BlockSection:
		if isBlank(b.Title) {
			return fmt.Errorf("%s (section): missing required title", formatBlockPath(path, depth))
		}
		if b.Blocks == nil {
			return fmt.Errorf("%s (section): missing required blocks array", formatBlockPath(path, depth))
		}
		return validateCardBlocks(b.Blocks, path, depth+1, totalBlocks, totalActions)

	case BlockStat:
		if isBlank(b.Label) {
			return fmt.Errorf("%s (stat): missing required label", formatBlockPath(path, depth))
		}
		if isBlank(b.Value) {
			return fmt.Errorf("%s (stat): missing required value", formatBlockPath(path, depth))
		}
		return nil

	case BlockProgress:
		if isBlank(b.Label) {
			return fmt.Errorf("%s (progress): missing required label", formatBlockPath(path, depth))
		}
		if b.Progress == nil {
			return fmt.Errorf("%s (progress): missing required progress value", formatBlockPath(path, depth))
		}
		if !isValidNonNeg(*b.Progress) {
			return fmt.Errorf("%s.progress must be a finite number >= 0, got %v", formatBlockPath(path, depth), *b.Progress)
		}
		if b.Max != nil {
			if !isFinite(*b.Max) || *b.Max <= 0 {
				return fmt.Errorf("%s.max must be a finite number > 0, got %v", formatBlockPath(path, depth), *b.Max)
			}
		}
		return nil

	case BlockBadge:
		if isBlank(b.Label) {
			return fmt.Errorf("%s (badge): missing required label", formatBlockPath(path, depth))
		}
		return nil

	case BlockKVList:
		if b.Items == nil {
			return fmt.Errorf("%s (kv_list): missing required items array", formatBlockPath(path, depth))
		}
		if len(b.Items) > MaxKVItems {
			return fmt.Errorf("%s (kv_list): %d items exceeds max %d", formatBlockPath(path, depth), len(b.Items), MaxKVItems)
		}
		for i := range b.Items {
			if isBlank(b.Items[i].Key) {
				return fmt.Errorf("%s.items[%d]: missing required key", formatBlockPath(path, depth), i)
			}
		}
		return nil

	case BlockTable:
		if len(b.Columns) == 0 {
			return fmt.Errorf("%s (table): missing required columns", formatBlockPath(path, depth))
		}
		if len(b.Columns) > MaxTableColumns {
			return fmt.Errorf("%s (table): %d columns exceeds max %d", formatBlockPath(path, depth), len(b.Columns), MaxTableColumns)
		}
		for i := range b.Columns {
			col := &b.Columns[i]
			if isBlank(col.Label) {
				return fmt.Errorf("%s.columns[%d]: missing required label", formatBlockPath(path, depth), i)
			}
			if col.Align != "" && col.Align != AlignLeft && col.Align != AlignCenter && col.Align != AlignRight {
				return fmt.Errorf("%s.columns[%d].align invalid %q", formatBlockPath(path, depth), i, col.Align)
			}
		}
		if b.Rows == nil {
			return fmt.Errorf("%s (table): missing required rows array", formatBlockPath(path, depth))
		}
		if len(b.Rows) > MaxTableRows {
			return fmt.Errorf("%s (table): %d rows exceeds max %d", formatBlockPath(path, depth), len(b.Rows), MaxTableRows)
		}
		numCols := len(b.Columns)
		for i, row := range b.Rows {
			if len(row) != numCols {
				return fmt.Errorf("%s.rows[%d]: has %d cells, want %d", formatBlockPath(path, depth), i, len(row), numCols)
			}
		}
		return nil

	case BlockSparkline:
		if len(b.Values) == 0 {
			return fmt.Errorf("%s (sparkline): missing required values", formatBlockPath(path, depth))
		}
		if len(b.Values) > MaxSparklinePoints {
			return fmt.Errorf("%s (sparkline): %d points exceeds max %d", formatBlockPath(path, depth), len(b.Values), MaxSparklinePoints)
		}
		for i, v := range b.Values {
			if !isFinite(v) {
				return fmt.Errorf("%s.values[%d]: must be finite, got %v", formatBlockPath(path, depth), i, v)
			}
		}
		if b.Min != nil && !isFinite(*b.Min) {
			return fmt.Errorf("%s.min: must be finite, got %v", formatBlockPath(path, depth), *b.Min)
		}
		if b.Max != nil && !isFinite(*b.Max) {
			return fmt.Errorf("%s.max: must be finite, got %v", formatBlockPath(path, depth), *b.Max)
		}
		if b.Min != nil && b.Max != nil && *b.Min > *b.Max {
			return fmt.Errorf("%s: min (%v) must be <= max (%v)", formatBlockPath(path, depth), *b.Min, *b.Max)
		}
		return nil

	case BlockAction:
		if b.Action == nil {
			return fmt.Errorf("%s (action): missing required action object", formatBlockPath(path, depth))
		}
		*totalActions++
		if *totalActions > MaxCardActions {
			return fmt.Errorf("card probe exceeds max %d actions", MaxCardActions)
		}
		return validateCardAction(b.Action, path, depth, -1)

	default:
		return fmt.Errorf("%s: unsupported block type %q", formatBlockPath(path, depth), b.Type)
	}
}

func validateCardAction(a *CardAction, blockPath *[MaxCardDepth]int, blockDepth, actionIdx int) error {
	if isBlank(a.Label) {
		return fmt.Errorf("%s: missing required label", formatActionPath(blockPath, blockDepth, actionIdx))
	}
	if len(a.Label) > MaxActionLabelLen {
		return fmt.Errorf("%s.label exceeds max length %d", formatActionPath(blockPath, blockDepth, actionIdx), MaxActionLabelLen)
	}
	if hasControlChar(a.Label) {
		return fmt.Errorf("%s.label must not contain control characters", formatActionPath(blockPath, blockDepth, actionIdx))
	}
	switch a.Kind {
	case ActionOpenURL:
		return validateSafeHTTPURL(a.URL, blockPath, blockDepth, actionIdx)

	case ActionCopy:
		if a.Value == "" {
			return fmt.Errorf("%s (copy): missing required value", formatActionPath(blockPath, blockDepth, actionIdx))
		}
		if len(a.Value) > MaxActionCopyLen {
			return fmt.Errorf("%s.value exceeds max length %d", formatActionPath(blockPath, blockDepth, actionIdx), MaxActionCopyLen)
		}
		return nil

	case ActionRefresh:
		if a.Target != "" {
			return validateSafeToken(a.Target, MaxActionTargetLen, blockPath, blockDepth, actionIdx)
		}
		return nil

	case ActionPigeonCall:
		if !validPigeonMachine(a.Machine) {
			return fmt.Errorf("%s (pigeon_call): invalid machine %q", formatActionPath(blockPath, blockDepth, actionIdx), a.Machine)
		}
		if !validPigeonAction(a.Action) {
			return fmt.Errorf("%s (pigeon_call): invalid action %q", formatActionPath(blockPath, blockDepth, actionIdx), a.Action)
		}
		if a.Action == "shell" {
			return fmt.Errorf("%s (pigeon_call): raw shell actions are forbidden in cards", formatActionPath(blockPath, blockDepth, actionIdx))
		}
		return nil

	case ActionRexFocus:
		if isBlank(a.Target) {
			return fmt.Errorf("%s (rex_focus): missing required target", formatActionPath(blockPath, blockDepth, actionIdx))
		}
		return validateSafeToken(a.Target, MaxActionTargetLen, blockPath, blockDepth, actionIdx)

	default:
		return fmt.Errorf("%s: unsupported action kind %q", formatActionPath(blockPath, blockDepth, actionIdx), a.Kind)
	}
}

func validPigeonMachine(s string) bool {
	if len(s) == 0 || len(s) > 48 {
		return false
	}
	c0 := s[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= '0' && c0 <= '9')) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}

func validPigeonAction(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	c0 := s[0]
	if c0 < 'a' || c0 > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == '-') {
			return false
		}
	}
	return true
}

func validateSafeHTTPURL(raw string, blockPath *[MaxCardDepth]int, blockDepth, actionIdx int) error {
	if isBlank(raw) {
		return fmt.Errorf("%s.url: missing required url", formatActionPath(blockPath, blockDepth, actionIdx))
	}
	if len(raw) > MaxActionURLLen {
		return fmt.Errorf("%s.url exceeds max length %d", formatActionPath(blockPath, blockDepth, actionIdx), MaxActionURLLen)
	}
	if hasControlChar(raw) {
		return fmt.Errorf("%s.url must not contain control characters", formatActionPath(blockPath, blockDepth, actionIdx))
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%s.url: invalid url: %w", formatActionPath(blockPath, blockDepth, actionIdx), err)
	}
	if u.Scheme != "https" && u.Scheme != "http" && !strings.EqualFold(u.Scheme, "https") && !strings.EqualFold(u.Scheme, "http") {
		return fmt.Errorf("%s.url: scheme %q not allowed (must be http or https)", formatActionPath(blockPath, blockDepth, actionIdx), u.Scheme)
	}
	if u.Host == "" {
		return fmt.Errorf("%s.url: missing host", formatActionPath(blockPath, blockDepth, actionIdx))
	}
	if u.User != nil {
		return fmt.Errorf("%s.url: embedded credentials are forbidden", formatActionPath(blockPath, blockDepth, actionIdx))
	}
	return nil
}

func validateSafeToken(val string, maxLen int, blockPath *[MaxCardDepth]int, blockDepth, actionIdx int) error {
	if len(val) > maxLen {
		return fmt.Errorf("%s.target exceeds max length %d", formatActionPath(blockPath, blockDepth, actionIdx), maxLen)
	}
	if len(val) > 0 && val[0] == '-' {
		return fmt.Errorf("%s.target must not start with '-'", formatActionPath(blockPath, blockDepth, actionIdx))
	}
	for i := 0; i < len(val); i++ {
		c := val[i]
		if c <= 0x20 || c == 0x7f {
			return fmt.Errorf("%s.target must not contain whitespace or control characters", formatActionPath(blockPath, blockDepth, actionIdx))
		}
	}
	return nil
}

func hasControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
