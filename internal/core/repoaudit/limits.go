package repoaudit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"github.com/andrew-bierman/abacus/internal/pace"
)

// decodeJSONDocument decodes exactly one JSON value with numbers kept as json.Number.
func decodeJSONDocument(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("not valid JSON")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("has trailing data after JSON value")
	}
	return v, nil
}

func asObject(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok
}

// validateLimitsFile validates limits.json with the same parser `pace` uses, so the audit
// row and the metric command can never disagree about whether a threshold document is valid.
func validateLimitsFile(data []byte) []string {
	return pace.ValidateLimits(data)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	// Small maps only; insertion sort keeps this allocation-light and deterministic.
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}
