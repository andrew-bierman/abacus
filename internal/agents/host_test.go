package agents

import (
	"context"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/load"
)

func TestCPUSamplerNeedsABaselineAndHoldsAMinimumWindow(t *testing.T) {
	clock := time.Unix(1000, 0)
	cur := cpu.TimesStat{User: 10, Idle: 90}
	s := &cpuSampler{now: func() time.Time { return clock },
		times: func(context.Context) (cpu.TimesStat, bool) { return cur, true }}
	if p := s.sample(context.Background()); p != nil {
		t.Fatalf("first sample has no baseline, got %v", *p)
	}
	clock, cur = clock.Add(100*time.Millisecond), cpu.TimesStat{User: 60, Idle: 90}
	if p := s.sample(context.Background()); p != nil {
		t.Fatalf("a read inside the minimum window must not measure, got %v", *p)
	}
	clock = clock.Add(2 * time.Second) // 50 busy ticks and 50 idle ticks since the baseline
	cur = cpu.TimesStat{User: 60, Idle: 140}
	if p := s.sample(context.Background()); p == nil || *p != 50 {
		t.Fatalf("share = %v, want 50", p)
	}
	clock = clock.Add(10 * time.Millisecond)
	cur = cpu.TimesStat{User: 160, Idle: 140}
	if p := s.sample(context.Background()); p == nil || *p != 50 {
		t.Fatalf("a read inside the window repeats the last share, got %v", p)
	}
	clock = clock.Add(2 * time.Second)
	if p := s.sample(context.Background()); p == nil || *p != 100 {
		t.Fatalf("share = %v, want 100", p)
	}
	// no time passed on the counters: the share is unchanged, never a division by zero
	clock = clock.Add(2 * time.Second)
	if p := s.sample(context.Background()); p == nil || *p != 100 {
		t.Fatalf("zero delta changed the share: %v", p)
	}
}

func TestWindowsLoadWarmUpIsAbsentNotZero(t *testing.T) {
	zero, real := &load.AvgStat{}, &load.AvgStat{Load1: 0.5, Load5: 0.4, Load15: 0.3}
	if loadOf(zero, "windows") != nil {
		t.Fatal("an all-zero Windows load is the sampler warming up")
	}
	if l := loadOf(zero, "linux"); len(l) != 3 {
		t.Fatalf("an idle unix machine really has load 0: %v", l)
	}
	if l := loadOf(real, "windows"); len(l) != 3 || l[0] != 0.5 {
		t.Fatalf("%v", l)
	}
	if loadOf(nil, "linux") != nil {
		t.Fatal("nil load")
	}
}
