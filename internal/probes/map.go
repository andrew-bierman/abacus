package probes

import (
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

	var input any
	if err := json.Unmarshal(rawJSON, &input); err != nil {
		return nil, fmt.Errorf("decode probe input JSON: %w", err)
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
