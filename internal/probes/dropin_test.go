package probes

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestDiscoverDropins_FiltersUnsafeAndParsesTTL(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	// Missing directory returns nil, nil
	if got, err := DiscoverDropins(filepath.Join(dir, "missing")); err != nil || len(got) != 0 {
		t.Fatalf("missing dir: got=%v err=%v", got, err)
	}

	sub := filepath.Join(dir, "probes.d")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}

	// Valid executable with SwiftBar-style TTL (5m)
	validScript := filepath.Join(sub, "custom-quota.5m.sh")
	scriptBody := "#!/bin/sh\necho '{\"schema\":\"abacus.quota.v1\",\"collected_at\":\"2026-12-29T00:15:00Z\",\"entries\":[]}'\n"
	if err := os.WriteFile(validScript, []byte(scriptBody), 0o700); err != nil {
		t.Fatal(err)
	}

	// Non-executable file is skipped
	if err := os.WriteFile(filepath.Join(sub, "readme.txt"), []byte("ignore"), 0o600); err != nil {
		t.Fatal(err)
	}

	// World-writable script is skipped for safety
	if err := os.WriteFile(filepath.Join(sub, "unsafe.sh"), []byte(scriptBody), 0o777); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(filepath.Join(sub, "unsafe.sh"), 0o777)

	// Hidden file is skipped
	if err := os.WriteFile(filepath.Join(sub, ".hidden.sh"), []byte(scriptBody), 0o700); err != nil {
		t.Fatal(err)
	}

	dropins, err := DiscoverDropins(sub)
	if err != nil {
		t.Fatalf("DiscoverDropins: %v", err)
	}
	if len(dropins) != 1 {
		t.Fatalf("expected 1 safe dropin, got %d: %+v", len(dropins), dropins)
	}
	if dropins[0].Name != "custom-quota" || dropins[0].TTL != 5*time.Minute {
		t.Fatalf("unexpected dropin: %+v", dropins[0])
	}

	decoded, err := RunDropin(context.Background(), dropins[0])
	if err != nil {
		t.Fatalf("RunDropin: %v", err)
	}
	if _, ok := decoded.(QuotaPayload); !ok {
		t.Fatalf("expected QuotaPayload, got %T", decoded)
	}
}

func TestDropinRunner_TTLCacheCoalescingAndRunAll(t *testing.T) {
	t.Parallel()
	var runs atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})

	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	runner := &DropinRunner{
		Now: func() time.Time { return now },
		Run: func(ctx context.Context, d Dropin) (any, error) {
			if d.Path == "/p/a" && runs.Add(1) == 1 {
				close(entered)
				<-release
			}
			return QuotaPayload{Schema: SchemaQuotaV1, Probe: d.Name, Host: "nucbox", CollectedAt: "2026-12-29T12:00:00Z"}, nil
		},
	}

	d := Dropin{Name: "a", Path: "/p/a", TTL: time.Minute}
	const waiters = 6
	errs := make(chan error, waiters)
	for i := 0; i < waiters; i++ {
		go func() {
			_, err := runner.Fetch(context.Background(), d)
			errs <- err
		}()
	}
	<-entered
	close(release)
	for i := 0; i < waiters; i++ {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent Fetch %d failed: %v", i, err)
		}
	}
	if got := runs.Load(); got != 1 {
		t.Fatalf("expected 1 execution across %d concurrent misses, got %d", waiters, got)
	}

	// Second call within TTL hits cache.
	if _, err := runner.Fetch(context.Background(), d); err != nil {
		t.Fatalf("cached Fetch failed: %v", err)
	}
	if got := runs.Load(); got != 1 {
		t.Fatalf("expected cache hit within TTL, got %d executions", got)
	}

	// RunAll runs multiple drop-ins and preserves order.
	res := runner.RunAll(context.Background(), []Dropin{
		d,
		{Name: "b", Path: "/p/b", TTL: time.Minute},
	})
	if len(res) != 2 || res[0].Dropin.Name != "a" || res[1].Dropin.Name != "b" || res[0].Err != nil || res[1].Err != nil {
		t.Fatalf("unexpected RunAll results: %+v", res)
	}
}
