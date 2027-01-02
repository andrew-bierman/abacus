package release

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// licensePolicy is docs/license-policy.json: the SPDX ids abacus accepts (GPL-3.0-or-later overall),
// the ids it refuses, each module linked into cmd/abacus with its SPDX id, and the built-in tools
// that are pending a decision.
type licensePolicy struct {
	Allowed    []string          `json:"allowed"`
	Denied     []string          `json:"denied"`
	Modules    map[string]string `json:"modules"`
	Exceptions map[string]string `json:"exceptions"`
}

// checkLicenses returns one violation per problem. linked maps each module linked into the binary to
// its version; tools maps each add-on tool to the license string in internal/core/pins.go.
func checkLicenses(policy licensePolicy, linked map[string]string, tools map[string]string) []string {
	var out []string
	check := func(what, expr string) {
		ids := spdxIDs(expr)
		if len(ids) == 0 {
			out = append(out, what+" has no license")
		}
		for _, id := range ids {
			if contains(policy.Denied, id) {
				out = append(out, what+" is licensed "+id+", which is denied")
			} else if !contains(policy.Allowed, id) {
				out = append(out, what+" is licensed "+id+", which is not in the allowed list")
			}
		}
	}
	for _, m := range sortedKeys(linked) {
		spdx, ok := policy.Modules[m]
		if !ok {
			out = append(out, "module "+m+" "+linked[m]+" is linked into cmd/abacus but has no entry in docs/license-policy.json")
			continue
		}
		check("module "+m, spdx)
	}
	for _, m := range sortedKeys(policy.Modules) {
		if _, ok := linked[m]; !ok {
			out = append(out, "module "+m+" is in docs/license-policy.json but no longer linked into cmd/abacus; remove it")
		}
	}
	for _, name := range sortedKeys(tools) {
		if _, ok := policy.Exceptions[name]; ok {
			continue
		}
		first := strings.FieldsFunc(tools[name], func(r rune) bool { return r == ' ' || r == '(' })
		if len(first) == 0 {
			out = append(out, "tool "+name+" has no license")
			continue
		}
		check("tool "+name, first[0])
	}
	return out
}

// spdxIDs are the license ids in an expression such as "BSD-3-Clause AND Apache-2.0"; every id must
// pass the policy, so AND and OR are both held to all of them.
func spdxIDs(expr string) []string {
	var ids []string
	for _, f := range strings.FieldsFunc(expr, func(r rune) bool { return r == ' ' || r == '(' || r == ')' }) {
		if f != "AND" && f != "OR" {
			ids = append(ids, f)
		}
	}
	return ids
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Fixture for the gate's own failure mode: an AGPL module and a linked module with no policy entry
// must both be reported, or the gate cannot fail.
func TestLicenseGate_FailsOnDenied(t *testing.T) {
	t.Parallel()
	policy := licensePolicy{
		Allowed: []string{"MIT"},
		Denied:  []string{"AGPL-3.0"},
		Modules: map[string]string{"example.com/ok": "MIT", "example.com/agpl": "AGPL-3.0"},
	}
	linked := map[string]string{"example.com/ok": "v1.0.0", "example.com/agpl": "v1.0.0", "example.com/unknown": "v0.1.0"}
	got := strings.Join(checkLicenses(policy, linked, nil), "\n")
	for _, want := range []string{"example.com/agpl", "example.com/unknown"} {
		if !strings.Contains(got, want) {
			t.Errorf("checkLicenses did not report %s; violations:\n%s", want, got)
		}
	}
}

// The repo gate: every module linked into cmd/abacus (union over the four shipped platforms) and every
// built-in tool is covered by docs/license-policy.json, and the policy names nothing stale.
func TestLicenseGate_Repo(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "license-policy.json"))
	must(t, err)
	var policy licensePolicy
	must(t, json.Unmarshal(raw, &policy))

	cmd := exec.Command("go", "run", "./internal/release/cmd/pins")
	cmd.Dir = filepath.Join("..", "..")
	b, err := cmd.Output()
	must(t, err)
	var pinned struct {
		Tools []struct {
			Name    string `json:"name"`
			License string `json:"license"`
		} `json:"tools"`
	}
	must(t, json.Unmarshal(b, &pinned))
	tools := map[string]string{}
	for _, tl := range pinned.Tools {
		tools[tl.Name] = tl.License
	}

	linked := licenseGateLinked(t)
	for _, v := range checkLicenses(policy, linked, tools) {
		t.Error(v)
	}
}

// licenseGateLinked is the union of modules compiled into cmd/abacus on each shipped platform (cgo off,
// as the release builds it). Skips when the module cache is not populated, rather than failing offline.
func licenseGateLinked(t *testing.T) map[string]string {
	t.Helper()
	linked := map[string]string{}
	for _, p := range [][2]string{{"linux", "amd64"}, {"linux", "arm64"}, {"darwin", "amd64"}, {"darwin", "arm64"}} {
		for m, v := range licenseGateLinkedFor(t, p[0], p[1]) {
			linked[m] = v
		}
	}
	return linked
}

// licenseGateLinkedFor is the modules compiled into cmd/abacus for one platform.
func licenseGateLinkedFor(t *testing.T, goos, goarch string) map[string]string {
	t.Helper()
	linked := map[string]string{}
	for _, p := range [][2]string{{goos, goarch}} {
		cmd := exec.Command("go", "list", "-deps", "-f", `{{with .Module}}{{if not .Main}}{{.Path}}{{"\t"}}{{.Version}}{{end}}{{end}}`, "./cmd/abacus")
		cmd.Dir = filepath.Join("..", "..")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+p[0], "GOARCH="+p[1])
		out, err := cmd.CombinedOutput()
		if err != nil {
			for _, s := range []string{"module lookup disabled", "missing go.sum entry", "cannot find module providing", "no required module provides"} {
				if strings.Contains(string(out), s) {
					t.Skipf("module cache is incomplete (go list: %s); run go mod download", strings.TrimSpace(string(out)))
				}
			}
			t.Fatalf("go list %s/%s: %v\n%s", p[0], p[1], err, out)
		}
		for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if f := strings.Split(l, "\t"); len(f) == 2 && f[0] != "" {
				linked[f[0]] = f[1]
			}
		}
	}
	return linked
}
