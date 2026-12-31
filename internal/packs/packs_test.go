package packs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadAndPreview(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "demo")
	_ = os.MkdirAll(dir, 0o750)
	_ = os.WriteFile(filepath.Join(dir, "pack.json"), []byte(`{"name":"demo","tracker":"files","addons":["tk"]}`), 0o600)
	m, err := Load(root, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if m.Tracker != "files" || len(m.Addons) != 1 {
		t.Fatalf("bad manifest: %+v", m)
	}
	if got := Preview(m); got == "" {
		t.Fatal("empty preview")
	}
	if _, err := Load(root, "nope"); err == nil {
		t.Fatal("want error for missing pack")
	}
	names, err := List(root)
	if err != nil || len(names) != 1 || names[0] != "demo" {
		t.Fatalf("list: %v %v", names, err)
	}
}

func TestFactoryPackConfiguresLambe(t *testing.T) {
	m, err := Load("../../packs", "factory")
	if err != nil {
		t.Fatal(err)
	}
	if m.Lambe == nil || len(m.Lambe.Command) != 3 || m.Lambe.Command[0] != "abacus" || m.Lambe.Command[1] != "tracker" || m.Lambe.Command[2] != "serve" {
		t.Fatalf("factory lambe command: %+v", m.Lambe)
	}
	if got := Preview(m); !strings.Contains(got, "lambe") || !strings.Contains(got, "abacus tracker serve") {
		t.Fatalf("preview missing lambe command: %s", got)
	}
}

func TestInstallWritesLambeConfigAndRemoveTakesIt(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	m := Manifest{Name: "factory", Lambe: &LambeConfig{Command: []string{"abacus", "tracker", "serve"}}}
	r, err := Install(context.Background(), m)
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, ".lambe", "config.yaml")
	b, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"type: command", "path: ..", `command: ["abacus", "tracker", "serve"]`} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("config missing %q:\n%s", want, b)
		}
	}
	if r.LambeFile != cfg {
		t.Fatalf("receipt lambe file: %q", r.LambeFile)
	}
	// A second install never overwrites an existing config.
	if err := os.WriteFile(cfg, []byte("custom: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(cfg); string(got) != "custom: true\n" {
		t.Fatalf("install overwrote config: %q", got)
	}
	if err := os.WriteFile(cfg, []byte("custom: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Remove takes out only what the pack added (the receipt's file).
	if err := os.WriteFile(cfg, []byte("custom: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, err := Remove("factory"); err != nil || !ok {
		t.Fatalf("remove: %v %v", ok, err)
	}
	if _, err := os.Stat(cfg); !os.IsNotExist(err) {
		t.Fatalf("remove left config behind: %v", err)
	}
}
