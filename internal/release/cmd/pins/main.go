// Command pins prints the add-on pins compiled into abacus as JSON, for the SBOM merge.
// It is the one source of pin data: internal/core/pins.go.
package main

import (
	"encoding/json"
	"os"

	"github.com/andrew-bierman/abacus/internal/core"
)

func main() {
	type asset struct {
		Asset  string `json:"asset"`
		SHA256 string `json:"sha256"`
		Member string `json:"member"`
	}
	type tool struct {
		Name    string           `json:"name"`
		Version string           `json:"version"`
		Repo    string           `json:"repo,omitempty"`
		License string           `json:"license,omitempty"`
		Kind    string           `json:"kind,omitempty"`
		Assets  map[string]asset `json:"assets,omitempty"`
	}
	tools := make([]tool, 0, len(core.AddonPins))
	for _, p := range core.AddonPins {
		t := tool{Name: p.Name, Version: p.Version, Repo: p.Repo, License: p.License, Kind: p.Kind}
		if len(p.Assets) > 0 {
			t.Assets = map[string]asset{}
			for k, a := range p.Assets {
				t.Assets[k] = asset{Asset: a.Asset, SHA256: a.SHA256, Member: a.Member}
			}
		}
		tools = append(tools, t)
	}
	b, err := json.MarshalIndent(map[string]any{"tools": tools}, "", "  ")
	if err != nil {
		panic(err)
	}
	os.Stdout.Write(append(b, '\n'))
}
