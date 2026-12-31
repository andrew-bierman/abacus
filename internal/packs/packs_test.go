package packs

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrew-bierman/abacus/internal/core"
)

func TestLoadAndPreview(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "demo")
	_ = os.MkdirAll(dir, 0o750)
	_ = os.WriteFile(filepath.Join(dir, "pack.json"), []byte(`{"name":"demo","tracker":"files","addons":["tk"]}`), 0o600)
	m, err := Load(os.DirFS(root), "demo")
	if err != nil {
		t.Fatal(err)
	}
	if m.Tracker != "files" || len(m.Addons) != 1 {
		t.Fatalf("bad manifest: %+v", m)
	}
	if got := Preview(m); got == "" {
		t.Fatal("empty preview")
	}
	if _, err := Load(os.DirFS(root), "nope"); err == nil {
		t.Fatal("want error for missing pack")
	}
	names, err := List(os.DirFS(root))
	if err != nil || len(names) != 1 || names[0] != "demo" {
		t.Fatalf("list: %v %v", names, err)
	}
}

func TestFactoryPackConfiguresLambe(t *testing.T) {
	m, err := Load(os.DirFS("../../packs"), "factory")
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
	orig, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"type: command", "path: ..", `command: ["abacus", "tracker", "serve"]`} {
		if !strings.Contains(string(orig), want) {
			t.Fatalf("config missing %q:\n%s", want, orig)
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
	// Remove leaves a user-modified file alone (the old test asserted
	// the bug: it deleted the custom file unconditionally).
	if ok, err := Remove("factory"); err != nil || !ok {
		t.Fatalf("remove: %v %v", ok, err)
	}
	if got, _ := os.ReadFile(cfg); string(got) != "custom: true\n" {
		t.Fatalf("remove deleted user-modified config: %q", got)
	}
	// Restoring the exact bytes the pack wrote lets remove take it out,
	// in a fresh install where the receipt still records the hash.
	dir2 := t.TempDir()
	t.Chdir(dir2)
	if _, err := Install(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if ok, err := Remove("factory"); err != nil || !ok {
		t.Fatalf("remove unchanged: %v %v", ok, err)
	}
	if _, err := os.Stat(filepath.Join(dir2, ".lambe", "config.yaml")); !os.IsNotExist(err) {
		t.Fatalf("remove left unchanged config behind: %v", err)
	}
}

func TestPackNameTraversalRejected(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"../../evil", "../evil", "a/b", "/abs", "", ".hidden", "UPPER", "a b"} {
		if _, err := Load(os.DirFS(root), name); err == nil {
			t.Errorf("Load(%q) accepted, want error", name)
		}
		if _, err := Remove(name); err == nil {
			t.Errorf("Remove(%q) accepted, want error", name)
		}
	}
	// A manifest whose name escapes must not be installed either.
	dir := filepath.Join(root, "demo")
	_ = os.MkdirAll(dir, 0o750)
	_ = os.WriteFile(filepath.Join(dir, "pack.json"), []byte(`{"name":"../../evil"}`), 0o600)
	if _, err := Load(os.DirFS(root), "demo"); err == nil {
		t.Fatal("Load accepted manifest name ../../evil")
	}
	if _, err := Install(context.Background(), Manifest{Name: "../../evil"}); err == nil {
		t.Fatal("Install accepted name ../../evil")
	}
}

func TestRemoveLeavesChangedConfigKeys(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	m := Manifest{Name: "cfgpack", Config: map[string]string{"tracker_dir": "/pack/tracker"}}
	if _, err := Install(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	path, err := core.DefaultConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	store := core.ConfigStore{Path: path}
	getDir := func() string {
		c, err := store.Load()
		if err != nil {
			t.Fatal(err)
		}
		return c.TrackerDir
	}
	if getDir() != "/pack/tracker" {
		t.Fatalf("after install tracker_dir=%q", getDir())
	}
	// User changes the key after install: remove must leave it.
	if err := store.Update(func(c *core.Config) error { return c.Set("tracker_dir", "/user/tracker") }); err != nil {
		t.Fatal(err)
	}
	if ok, err := Remove("cfgpack"); err != nil || !ok {
		t.Fatalf("remove: %v %v", ok, err)
	}
	if got := getDir(); got != "/user/tracker" {
		t.Fatalf("remove reset user-changed key to %q", got)
	}
	// Unchanged pack value is cleared by remove.
	if err := store.Update(func(c *core.Config) error { return c.Set("tracker_dir", "") }); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if ok, err := Remove("cfgpack"); err != nil || !ok {
		t.Fatalf("remove unchanged: %v %v", ok, err)
	}
	if got := getDir(); got != "" {
		t.Fatalf("remove left unchanged key %q", got)
	}
}

func TestInstallRecordsPartialInstall(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	oldInstall, oldInstalled := installAddon, installedAddon
	defer func() { installAddon, installedAddon = oldInstall, oldInstalled }()
	installedAddon = func(string) string { return "" }
	installAddon = func(_ context.Context, name string) (string, error) {
		if name == "second" {
			return "", errors.New("boom")
		}
		return "/tools/" + name, nil
	}
	r, err := Install(context.Background(), Manifest{Name: "partial", Addons: []string{"first", "second"}})
	if err == nil {
		t.Fatal("want error from second add-on")
	}
	if len(r.Addons) != 1 || r.Addons[0] != "first" {
		t.Fatalf("partial receipt addons: %v", r.Addons)
	}
	// The receipt on disk must already record the first add-on.
	p, err := receiptPath("partial")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("no partial receipt: %v", err)
	}
	var onDisk Receipt
	if err := json.Unmarshal(b, &onDisk); err != nil {
		t.Fatal(err)
	}
	if len(onDisk.Addons) != 1 || onDisk.Addons[0] != "first" {
		t.Fatalf("on-disk partial receipt: %+v", onDisk)
	}
}
