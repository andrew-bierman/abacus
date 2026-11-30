package agents

import (
	"context"
	"runtime"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"

	"github.com/andrew-bierman/abacus/internal/core"
)

// cpuMinWindow is the shortest span a CPU share is measured over. A read inside it repeats the last
// share, so a burst of reads (a serve client polling, a monitor reload) cannot produce a share over a
// few milliseconds, which is noise.
const cpuMinWindow = time.Second

// cpuSampler measures the share of CPU time spent busy between its own successive samples. It owns its
// baseline (gopsutil's package-level one is shared by every caller in the process), so one Local sees
// a steady series. The first sample has no baseline and reports nothing: a one-shot command such as
// `abacus agents --json` therefore carries no cpu_percent, rather than a share over its own few
// milliseconds of life.
type cpuSampler struct {
	mu    sync.Mutex
	times func(context.Context) (cpu.TimesStat, bool)
	now   func() time.Time
	has   bool
	last  cpu.TimesStat
	at    time.Time
	pct   *float64
}

func (s *cpuSampler) sample(ctx context.Context) *float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.has && now.Sub(s.at) < cpuMinWindow {
		return s.pct
	}
	t, ok := s.times(ctx)
	if !ok {
		return s.pct
	}
	if s.has {
		if total := t.Total() - s.last.Total(); total > 0 {
			busy := total - (t.Idle - s.last.Idle) - (t.Iowait - s.last.Iowait)
			p := busy / total * 100
			s.pct = &p
		}
	}
	s.has, s.last, s.at = true, t, now
	return s.pct
}

func realCPUTimes(ctx context.Context) (cpu.TimesStat, bool) {
	ts, err := cpu.TimesWithContext(ctx, false)
	if err != nil || len(ts) == 0 {
		return cpu.TimesStat{}, false
	}
	return ts[0], true
}

// newHostReader is the real machine reading of one Local. It reports only what each call returned: a
// part that failed stays nil, and core.CleanHost does the clamping at the door.
func newHostReader() func(context.Context) core.HostVitals {
	s := &cpuSampler{times: realCPUTimes, now: time.Now}
	return func(ctx context.Context) core.HostVitals {
		h := core.HostVitals{CPUPercent: s.sample(ctx)}
		if m, err := mem.VirtualMemoryWithContext(ctx); err == nil && m != nil {
			used, total := int64(min(m.Used, maxHostBytes)), int64(min(m.Total, maxHostBytes))
			h.MemUsed, h.MemTotal = &used, &total
		}
		// load.Avg, not AvgWithContext: on Windows gopsutil starts a background sampler bound to the
		// first context it is given, and a per-read context would stop it after the first read.
		if a, err := load.Avg(); err == nil {
			h.Load = loadOf(a, runtime.GOOS)
		}
		return h
	}
}

// loadOf is the three averages, or nil when they are not a measurement. On Windows gopsutil estimates
// them from a sampler that starts at zero, so an all-zero answer is the warm-up, not an idle machine.
func loadOf(a *load.AvgStat, goos string) []float64 {
	if a == nil || (goos == "windows" && a.Load1 == 0 && a.Load5 == 0 && a.Load15 == 0) {
		return nil
	}
	return []float64{a.Load1, a.Load5, a.Load15}
}

// maxHostBytes keeps the uint64 to int64 conversion from wrapping; core rejects anything this large.
const maxHostBytes = uint64(1) << 62
