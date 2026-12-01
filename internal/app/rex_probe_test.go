package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
)

func TestRexProbeTimeoutFromEnvironment(t *testing.T) {
	const bad = "ABACUS_REX_PROBE_TIMEOUT=%s ignored: use a duration from 100ms to 30s (for example 2s); using 500ms"
	cases := []struct {
		name, value string
		want        time.Duration
		warn        string
	}{
		{name: "unset", value: "", want: 500 * time.Millisecond},
		{name: "30s bound", value: "30s", want: 30 * time.Second},
		{name: "100ms bound", value: "100ms", want: 100 * time.Millisecond},
		{name: "2s", value: "2s", want: 2 * time.Second},
		{name: "below bound", value: "99ms", want: 500 * time.Millisecond, warn: bad},
		{name: "above bound", value: "31s", want: 500 * time.Millisecond, warn: bad},
		{name: "zero", value: "0", want: 500 * time.Millisecond, warn: bad},
		{name: "negative", value: "-1s", want: 500 * time.Millisecond, warn: bad},
		{name: "not a duration", value: "abc", want: 500 * time.Millisecond, warn: bad},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, warn := rexProbeTimeout(func(k string) string {
				if k == "ABACUS_REX_PROBE_TIMEOUT" {
					return c.value
				}
				return ""
			})
			if got != c.want {
				t.Errorf("duration %v, want %v", got, c.want)
			}
			wantWarn := ""
			if c.warn != "" {
				wantWarn = strings.Replace(bad, "%s", c.value, 1)
			}
			if warn != wantWarn {
				t.Errorf("warning %q, want %q", warn, wantWarn)
			}
		})
	}
}

func TestRexProbeTimeoutWarningIsBoundedAndSanitized(t *testing.T) {
	long := strings.Repeat("9", 10*1024)
	_, warn := rexProbeTimeout(func(string) string { return long })
	if warn == "" || len(warn) > 300 {
		t.Fatalf("a 10 KB value must be truncated in the warning, got %d bytes", len(warn))
	}
	_, warn = rexProbeTimeout(func(string) string { return "5s\x1b[31m\x07\nevil" })
	if strings.ContainsAny(warn, "\x1b\x07\n") {
		t.Fatalf("control characters must not reach the warning: %q", warn)
	}
}

// slowRex answers the probe only after delay, so a short ABACUS_REX_PROBE_TIMEOUT times it out.
func slowRex(t *testing.T, delay string) string {
	t.Helper()
	body := `#!/bin/sh
case "$*" in
*version*) echo '{"rex_version":"1","platform":"x","dirty":false,"api_revision":13,"api_min_revision":10}' ;;
*ls*) sleep ` + delay + `; echo '{"sessions":[]}' ;;
esac
`
	p := filepath.Join(t.TempDir(), "stub-not-rex")
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestABACUS_REX_PROBE_TIMEOUTReachesTheModuleAndWarnsOnce(t *testing.T) {
	bin := slowRex(t, "0.3")
	detect := func(timeout string) (core.Detection, []string) {
		e := env(t, map[string]string{"ABACUS_REX_BIN": bin, "ABACUS_REX_PROBE_TIMEOUT": timeout})
		var warnings []string
		e.Warn = func(s string) { warnings = append(warnings, s) }
		entries := Build(cli.Options{}, e).Detect(context.Background())
		for _, en := range entries {
			if en.Module.ID() == "rex" {
				return en.Detection, warnings
			}
		}
		t.Fatal("rex must be registered")
		return core.Detection{}, nil
	}
	if det, _ := detect("100ms"); det.State != core.Incompatible {
		t.Fatalf("a 300 ms probe must time out at 100ms: %+v", det)
	}
	if det, _ := detect("30s"); det.State != core.Ready {
		t.Fatalf("a 300 ms probe must succeed at 30s: %+v", det)
	}
	if _, warnings := detect("bogus"); len(warnings) != 1 || !strings.Contains(warnings[0], "bogus") {
		t.Fatalf("a bad value warns exactly once: %q", warnings)
	}
}
