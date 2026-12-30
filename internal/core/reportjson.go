package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
)

var (
	schemaVersionKey   = []byte("schema_version")
	schemaVersionBytes = []byte(strconv.Itoa(SchemaVersion))
	demoKey            = []byte("demo")
	demoTrueBytes      = []byte("true")
)

// ReportJSON is a typed report as `--json` prints it: indented, with schema_version added. The CLI
// and the TUI's JSON panel both call it, so a panel shows exactly what the command line would.
func ReportJSON(v any) ([]byte, error) { return reportJSON(v, false) }

// DemoReportJSON is ReportJSON for a document made from demo fixtures: it also carries "demo": true.
func DemoReportJSON(v any) ([]byte, error) { return reportJSON(v, true) }

// ReportJSONCompact is ReportJSON on one line with no trailing newline: the same keys in the same
// order, for the serve protocol, where one message is one line. demo adds "demo": true.
func ReportJSONCompact(v any, demo bool) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if out, ok := assembleVersionedCompact(b, demo); ok {
		return out, nil
	}
	m, err := versionedFromBytes(b, demo)
	if err != nil {
		return nil, err
	}
	return json.Marshal(m)
}

func reportJSON(v any, demo bool) ([]byte, error) {
	compact, err := ReportJSONCompact(v, demo)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.Grow(len(compact) + len(compact)/4 + 16)
	if err := json.Indent(&buf, compact, "", "  "); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

func versionedFromBytes(b []byte, demo bool) (map[string]json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if m == nil {
		return nil, errors.New("report must be a JSON object")
	}
	m["schema_version"] = json.RawMessage(schemaVersionBytes)
	if demo {
		m["demo"] = json.RawMessage(demoTrueBytes)
	}
	return m, nil
}

type rawJSONField struct {
	key []byte
	val []byte
}

// assembleVersionedCompact inserts "schema_version" (and optional "demo":true) into a
// compact JSON object produced by json.Marshal without unmarshaling or re-marshaling
// its nested values, preserving exact alphabetical top-level key order.
func assembleVersionedCompact(b []byte, demo bool) ([]byte, bool) {
	fields, ok := splitTopLevelJSONObject(b)
	if !ok {
		return nil, false
	}
	fields = setJSONField(fields, schemaVersionKey, schemaVersionBytes)
	if demo {
		fields = setJSONField(fields, demoKey, demoTrueBytes)
	}
	slices.SortStableFunc(fields, func(a, c rawJSONField) int {
		return bytes.Compare(a.key, c.key)
	})
	// Deduplicate any duplicate keys keeping the last value (matching map unmarshal semantics).
	if len(fields) > 1 {
		n := 0
		for i := 0; i < len(fields); i++ {
			if i+1 < len(fields) && bytes.Equal(fields[i].key, fields[i+1].key) {
				continue
			}
			fields[n] = fields[i]
			n++
		}
		fields = fields[:n]
	}

	size := 2 // '{' + '}'
	for i, f := range fields {
		if i > 0 {
			size++ // ','
		}
		size += 1 + len(f.key) + 2 + len(f.val) // '"' + key + '":' + val
	}
	out := make([]byte, 0, size)
	out = append(out, '{')
	for i, f := range fields {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(out, '"')
		out = append(out, f.key...)
		out = append(out, '"', ':')
		out = append(out, f.val...)
	}
	out = append(out, '}')
	return out, true
}

func setJSONField(fields []rawJSONField, key, val []byte) []rawJSONField {
	for i := range fields {
		if bytes.Equal(fields[i].key, key) {
			fields[i].val = val
			return fields
		}
	}
	return append(fields, rawJSONField{key: key, val: val})
}

// splitTopLevelJSONObject splits a compact JSON object (as emitted by encoding/json.Marshal)
// into top-level unescaped key/raw-value byte slices. It returns ok=false on non-objects,
// escaped top-level keys, or unexpected syntax so the caller can fall back to encoding/json.
func splitTopLevelJSONObject(b []byte) ([]rawJSONField, bool) {
	n := len(b)
	if n < 2 || b[0] != '{' || b[n-1] != '}' {
		return nil, false
	}
	if n == 2 {
		return make([]rawJSONField, 0, 2), true
	}
	fields := make([]rawJSONField, 0, 16)
	i := 1
	for i < n-1 {
		if b[i] != '"' {
			return nil, false
		}
		keyStart := i + 1
		i = keyStart
		for i < n && b[i] != '"' {
			if b[i] == '\\' {
				return nil, false
			}
			i++
		}
		if i >= n {
			return nil, false
		}
		keyEnd := i
		i++ // skip closing '"'
		if i >= n || b[i] != ':' {
			return nil, false
		}
		i++ // skip ':'
		if i >= n {
			return nil, false
		}
		valStart := i
		switch b[i] {
		case '"':
			i++
			for i < n {
				c := b[i]
				if c == '\\' {
					i += 2
					continue
				}
				if c == '"' {
					i++
					break
				}
				i++
			}
			if i > n {
				return nil, false
			}
		case '{', '[':
			depth := 1
			inStr := false
			i++
			for i < n && depth > 0 {
				c := b[i]
				if inStr {
					if c == '\\' {
						i += 2
						continue
					}
					if c == '"' {
						inStr = false
					}
					i++
					continue
				}
				switch c {
				case '"':
					inStr = true
				case '{', '[':
					depth++
				case '}', ']':
					depth--
				}
				i++
			}
			if depth != 0 || inStr {
				return nil, false
			}
		default:
			for i < n && b[i] != ',' && b[i] != '}' {
				i++
			}
		}
		valEnd := i
		if valEnd <= valStart || i >= n {
			return nil, false
		}
		fields = append(fields, rawJSONField{key: b[keyStart:keyEnd], val: b[valStart:valEnd]})
		if b[i] == ',' {
			i++
			continue
		}
		if b[i] == '}' && i == n-1 {
			return fields, true
		}
		return nil, false
	}
	return nil, false
}
