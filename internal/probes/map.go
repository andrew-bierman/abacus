package probes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/itchyny/gojq"
)

const (
	defaultMapTimeout   = 2 * time.Second
	maxCompiledMapCache = 128
	maxNDJSONLines      = 10000
)

var (
	cachedHostname = sync.OnceValue(func() string {
		h, _ := os.Hostname()
		return h
	})
	probeMapCacheMu sync.RWMutex
	probeMapCache   = make(map[string]*gojq.Code)
)

func compileProbeMap(mapExpr string) (*gojq.Code, error) {
	probeMapCacheMu.RLock()
	code := probeMapCache[mapExpr]
	probeMapCacheMu.RUnlock()
	if code != nil {
		return code, nil
	}

	query, err := gojq.Parse(mapExpr)
	if err != nil {
		return nil, fmt.Errorf("parse probe map: %w", err)
	}
	compiled, err := gojq.Compile(query, gojq.WithVariables([]string{"$now", "$host"}))
	if err != nil {
		return nil, fmt.Errorf("compile probe map: %w", err)
	}

	probeMapCacheMu.Lock()
	if len(probeMapCache) >= maxCompiledMapCache {
		clear(probeMapCache)
	}
	probeMapCache[mapExpr] = compiled
	probeMapCacheMu.Unlock()
	return compiled, nil
}

// ApplyProbeMap evaluates a gojq `map` expression against rawJSON using current time and hostname
// for optional $now / $host variables, returning bounded JSON bytes.
func ApplyProbeMap(ctx context.Context, rawJSON []byte, mapExpr string) ([]byte, error) {
	return ApplyProbeMapWithVars(ctx, rawJSON, mapExpr, time.Now(), cachedHostname())
}

// ApplyProbeMapWithVars evaluates a gojq `map` expression with explicit $now and $host variables.
func ApplyProbeMapWithVars(ctx context.Context, rawJSON []byte, mapExpr string, now time.Time, host string) ([]byte, error) {
	if err := checkPayloadSize(rawJSON); err != nil {
		return nil, err
	}
	mapExpr = strings.TrimSpace(mapExpr)
	if mapExpr == "" {
		return nil, errors.New("probe map expression is empty")
	}

	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultMapTimeout)
		defer cancel()
	}

	input, err := decodeProbeMapInput(rawJSON)
	if err != nil {
		return nil, err
	}

	code, err := compileProbeMap(mapExpr)
	if err != nil {
		return nil, err
	}

	nowStr := now.UTC().Format(time.RFC3339)
	iter := code.RunWithContext(ctx, input, nowStr, host)
	v, ok := iter.Next()
	if !ok {
		return nil, errors.New("probe map produced no output")
	}
	if err, isErr := v.(error); isErr {
		return nil, fmt.Errorf("run probe map: %w", err)
	}

	out, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("encode mapped probe JSON: %w", err)
	}
	if len(out) > MaxPayloadBytes {
		return nil, fmt.Errorf("mapped probe payload exceeds %d bytes", MaxPayloadBytes)
	}
	return out, nil
}

// decodeProbeMapInput parses either a single JSON value or a newline-delimited JSON
// (NDJSON / JSON Lines) stream into a Go value consumable by gojq. NDJSON streams
// (such as `docker ps --format '{{json .}}'` or `bd export`) are presented as a JSON array.
func decodeProbeMapInput(rawJSON []byte) (any, error) {
	var single any
	firstErr := json.Unmarshal(rawJSON, &single)
	if firstErr == nil {
		return single, nil
	}

	trimmed := bytes.TrimSpace(rawJSON)
	if len(trimmed) == 0 || !bytes.ContainsRune(trimmed, '\n') {
		return nil, fmt.Errorf("decode probe input JSON: %w", firstErr)
	}

	rawLines := bytes.Split(trimmed, []byte("\n"))
	items := make([]any, 0, len(rawLines))
	for _, line := range rawLines {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		if len(items) >= maxNDJSONLines {
			return nil, fmt.Errorf("probe NDJSON input exceeds max %d lines", maxNDJSONLines)
		}
		var elem any
		if err := json.Unmarshal(line, &elem); err != nil {
			return nil, fmt.Errorf("decode probe input JSON: %w", firstErr)
		}
		items = append(items, elem)
	}
	if len(items) < 2 {
		return nil, fmt.Errorf("decode probe input JSON: %w", firstErr)
	}
	return items, nil
}
