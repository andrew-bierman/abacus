package tui

import (
	"context"

	"github.com/andrew-bierman/abacus/internal/core"
)

// DemoQueuesModule is the Queues provider for tests and demo sessions: the
// demo fixtures, read through the same path as the live adapter. It stands
// in for the in-process lambe module the TUI used to import.
type DemoQueuesModule struct{ demo bool }

// DemoQueues returns the demo-data Queues provider.
func DemoQueues() DemoQueuesModule { return DemoQueuesModule{demo: true} }

func (DemoQueuesModule) ID() string     { return "lambe" }
func (DemoQueuesModule) Name() string   { return "Lambe" }
func (m DemoQueuesModule) IsDemo() bool { return m.demo }
func (DemoQueuesModule) Detect(context.Context) core.Detection {
	return core.Detection{State: core.Ready, Version: "demo", APIVersion: 1, Source: core.SourceDemo}
}
func (DemoQueuesModule) Doctor(context.Context) []core.Check { return nil }
func (DemoQueuesModule) Status(context.Context) core.Status {
	if _, err := demoQueuesView(); err != nil {
		return core.Status{Unavailable: err.Error()}
	}
	return core.Status{Summary: "demo data"}
}
func (DemoQueuesModule) Read(context.Context) (queuesView, error) { return demoQueuesView() }
func (DemoQueuesModule) StartHint() string                        { return queuesStartHint }
func (DemoQueuesModule) Queues(ctx context.Context) (core.QueuesReport, error) {
	v, err := demoQueuesView()
	if err != nil {
		return core.QueuesReport{}, err
	}
	rep := queuesViewReport(v)
	rep.Header.Source = core.SourceSnapshot
	rep.Header.Reason = "demo data: fixtures, no live daemon"
	return rep, nil
}
