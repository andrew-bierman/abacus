package lambe

import (
	"embed"
	"encoding/json"
)

// The demo reads the vendored contract fixtures: no daemon, tool or network involved.
//
//go:embed testdata/contract/v1/*.json
var fixtures embed.FS

// NewDemo returns a Lambe module backed entirely by fixtures.
func NewDemo() *Module { return New(Options{Demo: true}) }

func demoView() (View, error) {
	var v View
	for name, dst := range map[string]any{"snapshot.json": &v.Snapshot, "queue.json": &v.Queue, "history.json": &v.History} {
		b, err := fixtures.ReadFile("testdata/contract/v1/" + name)
		if err != nil {
			return View{}, err
		}
		if err := json.Unmarshal(b, dst); err != nil {
			return View{}, err
		}
	}
	// The contract fixtures have ids only. Invented titles make the demo read like a real day.
	titles := map[string]string{"T-1": "Add a wish list to the shop", "T-2": "Retry failed webhooks", "T-3": "Keep the basket when a session expires"}
	for i := range v.Snapshot.Runs {
		v.Snapshot.Runs[i].Title, v.Snapshot.Runs[i].Repo = titles[v.Snapshot.Runs[i].Issue], "shop"
	}
	for i := range v.Snapshot.NeedsHuman {
		v.Snapshot.NeedsHuman[i].Title, v.Snapshot.NeedsHuman[i].Repo = titles[v.Snapshot.NeedsHuman[i].Issue], "shop"
	}
	return v, nil
}
