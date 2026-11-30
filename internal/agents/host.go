package agents

import (
	"context"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"

	"github.com/andrew-bierman/abacus/internal/core"
)

// readHost samples the machine through gopsutil. It reports only what each call returned: a part
// that failed stays nil (a platform without a load average has none), and core.CleanHost does the
// clamping at the door. CPU is the share since the previous sample in this process, so a one-shot
// command sees its own short window.
func readHost(ctx context.Context) core.HostVitals {
	var h core.HostVitals
	if p, err := cpu.PercentWithContext(ctx, 0, false); err == nil && len(p) > 0 {
		h.CPUPercent = &p[0]
	}
	if m, err := mem.VirtualMemoryWithContext(ctx); err == nil && m != nil {
		used, total := int64(min(m.Used, maxHostBytes)), int64(min(m.Total, maxHostBytes))
		h.MemUsed, h.MemTotal = &used, &total
	}
	if a, err := load.AvgWithContext(ctx); err == nil && a != nil {
		h.Load = []float64{a.Load1, a.Load5, a.Load15}
	}
	return h
}

// maxHostBytes keeps the uint64 to int64 conversion from wrapping; core rejects anything this large.
const maxHostBytes = uint64(1) << 62
