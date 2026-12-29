package embedtools

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

func validTool(name string) Tool {
	return Tool{
		Name:    name,
		Version: "1.0.0",
		File:    name + ".zst",
		Size:    1234,
		SHA256:  strings.Repeat("a", 64),
	}
}

func encodeManifest(t *testing.T, m Manifest) []byte {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	return b
}

func TestParseRejectsInvalidManifests(t *testing.T) {
	base := func() Manifest {
		return Manifest{Schema: 1, Tools: []Tool{validTool("rg")}}
	}

	tests := []struct {
		name string
		raw  []byte
	}{
		{name: "malformed JSON", raw: []byte(`{"schema":1,"tools":[`)},
		{name: "empty input", raw: nil},
		{name: "schema zero", raw: encodeManifest(t, func() Manifest {
			m := base()
			m.Schema = 0
			return m
		}())},
		{name: "schema unsupported", raw: encodeManifest(t, func() Manifest {
			m := base()
			m.Schema = 2
			return m
		}())},
		{name: "empty tools", raw: encodeManifest(t, Manifest{Schema: 1})},
		{name: "nil tools", raw: encodeManifest(t, Manifest{Schema: 1, Tools: []Tool{}})},
		{name: "duplicate tool name", raw: encodeManifest(t, Manifest{
			Schema: 1,
			Tools:  []Tool{validTool("rg"), validTool("rg")},
		})},
		{name: "empty tool name", raw: encodeManifest(t, Manifest{
			Schema: 1,
			Tools:  []Tool{validTool("")},
		})},
		{name: "uppercase tool name", raw: encodeManifest(t, Manifest{
			Schema: 1,
			Tools:  []Tool{validTool("RG")},
		})},
		{name: "tool name with slash", raw: encodeManifest(t, Manifest{
			Schema: 1,
			Tools:  []Tool{validTool("../rg")},
		})},
		{name: "tool name with dot", raw: encodeManifest(t, Manifest{
			Schema: 1,
			Tools:  []Tool{validTool("r.g")},
		})},
		{name: "tool name over length", raw: encodeManifest(t, Manifest{
			Schema: 1,
			Tools:  []Tool{validTool(strings.Repeat("a", 33))},
		})},
		{name: "unsafe tool file absolute", raw: encodeManifest(t, Manifest{
			Schema: 1,
			Tools: []Tool{func() Tool {
				tl := validTool("rg")
				tl.File = "/etc/passwd"
				return tl
			}()},
		})},
		{name: "unsafe tool file traversal", raw: encodeManifest(t, Manifest{
			Schema: 1,
			Tools: []Tool{func() Tool {
				tl := validTool("rg")
				tl.File = "../rg.zst"
				return tl
			}()},
		})},
		{name: "unsafe tool file empty", raw: encodeManifest(t, Manifest{
			Schema: 1,
			Tools: []Tool{func() Tool {
				tl := validTool("rg")
				tl.File = ""
				return tl
			}()},
		})},
		{name: "unsafe license file absolute", raw: encodeManifest(t, Manifest{
			Schema: 1,
			Tools: []Tool{func() Tool {
				tl := validTool("rg")
				tl.LicenseFile = "/LICENSE"
				return tl
			}()},
		})},
		{name: "unsafe license file traversal", raw: encodeManifest(t, Manifest{
			Schema: 1,
			Tools: []Tool{func() Tool {
				tl := validTool("rg")
				tl.LicenseFile = "licenses/../../LICENSE"
				return tl
			}()},
		})},
		{name: "unsafe licenses path absolute", raw: encodeManifest(t, Manifest{
			Schema:   1,
			Tools:    []Tool{validTool("rg")},
			Licenses: []string{"/etc/LICENSE"},
		})},
		{name: "unsafe licenses path traversal", raw: encodeManifest(t, Manifest{
			Schema:   1,
			Tools:    []Tool{validTool("rg")},
			Licenses: []string{"../LICENSE"},
		})},
		{name: "unsafe licenses path empty", raw: encodeManifest(t, Manifest{
			Schema:   1,
			Tools:    []Tool{validTool("rg")},
			Licenses: []string{""},
		})},
		{name: "missing sha256", raw: encodeManifest(t, Manifest{
			Schema: 1,
			Tools: []Tool{func() Tool {
				tl := validTool("rg")
				tl.SHA256 = ""
				return tl
			}()},
		})},
		{name: "short sha256", raw: encodeManifest(t, Manifest{
			Schema: 1,
			Tools: []Tool{func() Tool {
				tl := validTool("rg")
				tl.SHA256 = strings.Repeat("a", 63)
				return tl
			}()},
		})},
		{name: "uppercase sha256", raw: encodeManifest(t, Manifest{
			Schema: 1,
			Tools: []Tool{func() Tool {
				tl := validTool("rg")
				tl.SHA256 = strings.Repeat("A", 64)
				return tl
			}()},
		})},
		{name: "non-hex sha256", raw: encodeManifest(t, Manifest{
			Schema: 1,
			Tools: []Tool{func() Tool {
				tl := validTool("rg")
				tl.SHA256 = strings.Repeat("g", 64)
				return tl
			}()},
		})},
		{name: "zero size", raw: encodeManifest(t, Manifest{
			Schema: 1,
			Tools: []Tool{func() Tool {
				tl := validTool("rg")
				tl.Size = 0
				return tl
			}()},
		})},
		{name: "negative size", raw: encodeManifest(t, Manifest{
			Schema: 1,
			Tools: []Tool{func() Tool {
				tl := validTool("rg")
				tl.Size = -1
				return tl
			}()},
		})},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse(tc.raw)
			if err == nil {
				t.Fatalf("Parse accepted invalid manifest: %+v", got)
			}
			if got != nil {
				t.Fatalf("Parse returned manifest %+v alongside error %v", got, err)
			}
		})
	}
}

func TestParseAcceptsValidManifests(t *testing.T) {
	t.Run("without optional license files", func(t *testing.T) {
		want := Manifest{
			Schema: 1,
			Tools:  []Tool{validTool("rg"), validTool("fd")},
		}
		got, err := Parse(encodeManifest(t, want))
		if err != nil {
			t.Fatalf("Parse rejected valid manifest: %v", err)
		}
		if got.Schema != 1 || len(got.Tools) != len(want.Tools) {
			t.Fatalf("Parse returned %+v, want %+v", got, want)
		}
		for i := range want.Tools {
			if got.Tools[i] != want.Tools[i] {
				t.Errorf("tool %d = %+v, want %+v", i, got.Tools[i], want.Tools[i])
			}
		}
		if len(got.Licenses) != 0 {
			t.Errorf("Licenses = %v, want empty", got.Licenses)
		}
	})

	t.Run("with optional license files", func(t *testing.T) {
		rg := validTool("rg")
		rg.LicenseFile = "licenses/rg/LICENSE"
		fd := validTool("fd")
		fd.LicenseFile = "licenses/fd/LICENSE"
		want := Manifest{
			Schema:   1,
			Tools:    []Tool{rg, fd},
			Licenses: []string{"licenses/zlib/LICENSE", "licenses/other/LICENSES.txt"},
		}
		got, err := Parse(encodeManifest(t, want))
		if err != nil {
			t.Fatalf("Parse rejected valid manifest: %v", err)
		}
		if got.Schema != want.Schema {
			t.Errorf("Schema = %d, want %d", got.Schema, want.Schema)
		}
		if len(got.Tools) != len(want.Tools) {
			t.Fatalf("got %d tools, want %d", len(got.Tools), len(want.Tools))
		}
		for i := range want.Tools {
			if got.Tools[i] != want.Tools[i] {
				t.Errorf("tool %d = %+v, want %+v", i, got.Tools[i], want.Tools[i])
			}
		}
		if len(got.Licenses) != len(want.Licenses) {
			t.Fatalf("Licenses = %v, want %v", got.Licenses, want.Licenses)
		}
		for i := range want.Licenses {
			if got.Licenses[i] != want.Licenses[i] {
				t.Errorf("license %d = %q, want %q", i, got.Licenses[i], want.Licenses[i])
			}
		}
	})
}

func TestManifestToolLookup(t *testing.T) {
	rg := validTool("rg")
	fd := validTool("fd")
	m := Manifest{Schema: 1, Tools: []Tool{rg, fd}}

	got, ok := m.Tool("fd")
	if !ok {
		t.Fatal("Tool(fd) = miss, want hit")
	}
	if got != fd {
		t.Errorf("Tool(fd) = %+v, want %+v", got, fd)
	}

	if got, ok := m.Tool("missing"); ok {
		t.Errorf("Tool(missing) = %+v, true; want zero value, false", got)
	} else if got != (Tool{}) {
		t.Errorf("Tool(missing) = %+v, false; want zero value", got)
	}
}

func TestManifestHash(t *testing.T) {
	rg := validTool("rg")
	fd := validTool("fd")
	fd.SHA256 = strings.Repeat("b", 64)
	fd.Size = 4321

	base := Manifest{Schema: 1, Tools: []Tool{rg, fd}}
	baseHash := base.Hash()

	hex16 := regexp.MustCompile(`^[0-9a-f]{16}$`)
	if !hex16.MatchString(baseHash) {
		t.Fatalf("Hash() = %q, want 16-character lowercase hex", baseHash)
	}

	t.Run("stable across tool ordering", func(t *testing.T) {
		reordered := Manifest{Schema: 1, Tools: []Tool{fd, rg}}
		if got := reordered.Hash(); got != baseHash {
			t.Errorf("reordered Hash() = %q, want %q", got, baseHash)
		}
		// Hash must not mutate or depend on the receiver's slice order.
		if base.Tools[0].Name != "rg" || base.Tools[1].Name != "fd" {
			t.Errorf("Hash mutated tool order: %+v", base.Tools)
		}
		if got := base.Hash(); got != baseHash {
			t.Errorf("repeated Hash() = %q, want %q", got, baseHash)
		}
	})

	changes := []struct {
		name   string
		mutate func(*Manifest)
	}{
		{name: "tool name", mutate: func(m *Manifest) {
			m.Tools[0].Name = "ripgrep"
		}},
		{name: "tool hash", mutate: func(m *Manifest) {
			m.Tools[0].SHA256 = strings.Repeat("c", 64)
		}},
		{name: "tool size", mutate: func(m *Manifest) {
			m.Tools[0].Size++
		}},
	}
	for _, tc := range changes {
		t.Run("changes when "+tc.name+" changes", func(t *testing.T) {
			m := Manifest{Schema: 1, Tools: []Tool{rg, fd}}
			tc.mutate(&m)
			got := m.Hash()
			if !hex16.MatchString(got) {
				t.Errorf("Hash() = %q, want 16-character lowercase hex", got)
			}
			if got == baseHash {
				t.Errorf("Hash() = %q unchanged after %s changed", got, tc.name)
			}
		})
	}
}
