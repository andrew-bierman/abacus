package lambe

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUnitConfigReadsLaunchdAndSystemdAndIgnoresMissingFiles(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "hub & co.yaml")
	if err := os.WriteFile(cfg, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	plist := filepath.Join(dir, "u.plist")
	os.WriteFile(plist, []byte("<array><string>/b/lambe</string><string>run</string><string>-config</string>\n<string>"+filepath.Join(dir, "hub &amp; co.yaml")+"</string></array>"), 0o600)
	if got := unitConfig([]string{plist}); got != cfg {
		t.Fatalf("plist: %q", got)
	}
	svc := filepath.Join(dir, "lambe.service")
	os.WriteFile(svc, []byte("ExecStart=/b/lambe run -config \""+cfg+"\"\n"), 0o600)
	if got := unitConfig([]string{svc}); got != cfg {
		t.Fatalf("systemd: %q", got)
	}
	plain := filepath.Join(dir, "hub.yaml")
	if err := os.WriteFile(plain, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"a flag after an unquoted path": "ExecStart=/b/lambe run -config " + plain + " -verbose\n",
		"-config=path":                  "ExecStart=/b/lambe run -config=" + plain + "\n",
		"a commented ExecStart first":   "# ExecStart=/b/lambe run -config " + cfg + "\n; ExecStart=/b/lambe run -config " + cfg + "\nExecStart=/b/lambe run -config " + plain + "\n",
	} {
		os.WriteFile(svc, []byte(body), 0o600)
		if got := unitConfig([]string{svc}); got != plain {
			t.Errorf("systemd, %s: %q, want %q", name, got, plain)
		}
	}
	os.WriteFile(plist, []byte("<string>-config</string><string>"+filepath.Join(dir, "gone.yaml")+"</string>"), 0o600)
	if unitConfig([]string{filepath.Join(dir, "none"), plist}) != "" {
		t.Fatal("a unit naming a missing file, or no unit, gives no config (fall back to Abacus's own)")
	}
}
