package tailscale

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const statusJSON = `{
  "Self": {"DNSName": "nucbox.tailnet.ts.net."},
  "Peer": {
    "p1": {"HostName": "macmini", "DNSName": "macmini.tailnet.ts.net.", "Online": true, "OS": "macOS"},
    "p2": {"HostName": "offline-box", "DNSName": "offline.tailnet.ts.net.", "Online": false, "OS": "linux"},
    "p3": {"HostName": "hetzner-5", "DNSName": "hetzner-5.tailnet.ts.net.", "Online": true, "OS": "linux"},
    "p4": {"HostName": "andrew-iphone", "DNSName": "iphone.tailnet.ts.net.", "Online": true, "OS": "iOS"},
    "p5": {"HostName": "ip-worker", "DNSName": "", "TailscaleIPs": ["100.64.2.9"], "Online": true, "OS": "linux"},
    "p6": {"HostName": "nucbox", "DNSName": "nucbox.tailnet.ts.net.", "Online": true, "OS": "linux"}
  }
}`

func writeStatus(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "status.json")
	if err := os.WriteFile(p, []byte(statusJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func capture(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	fn()
	w.Close()
	os.Stdout = old
	buf := make([]byte, 1<<16)
	n, _ := r.Read(buf)
	return string(buf[:n])
}

func TestMachinesFiltersOfflineMobileAndSelf(t *testing.T) {
	out := capture(t, func() {
		if code := Run([]string{"--status-file", writeStatus(t), "machines", "--json"}); code != 0 {
			t.Fatalf("machines exit = %d", code)
		}
	})
	var doc struct {
		SchemaVersion int `json:"schema_version"`
		Machines      []struct {
			Name    string   `json:"name"`
			DNSName string   `json:"dns_name"`
			IPs     []string `json:"ips"`
			Online  bool     `json:"online"`
			OS      string   `json:"os"`
			Source  string   `json:"source"`
		} `json:"machines"`
		SkippedMobile int `json:"skipped_mobile"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.SchemaVersion != 1 || doc.SkippedMobile != 1 {
		t.Fatalf("doc = %s", out)
	}
	if len(doc.Machines) != 3 {
		t.Fatalf("machines = %s", out)
	}
	// Sorted by name: hetzner-5, ip-worker, macmini.
	if doc.Machines[0].Name != "hetzner-5" || doc.Machines[1].Name != "ip-worker" || doc.Machines[2].Name != "macmini" {
		t.Fatalf("names = %+v", doc.Machines)
	}
	if doc.Machines[1].DNSName != "" || len(doc.Machines[1].IPs) != 1 || doc.Machines[1].IPs[0] != "100.64.2.9" {
		t.Fatalf("ip-worker = %+v", doc.Machines[1])
	}
	if doc.Machines[2].DNSName != "macmini.tailnet.ts.net" || doc.Machines[2].Source != "tailscale" || !doc.Machines[2].Online {
		t.Fatalf("macmini = %+v", doc.Machines[2])
	}
}

func TestMachinesIncludeMobile(t *testing.T) {
	out := capture(t, func() {
		if code := Run([]string{"--include-mobile", "--status-file", writeStatus(t), "machines", "--json"}); code != 0 {
			t.Fatalf("machines exit = %d", code)
		}
	})
	if !strings.Contains(out, `"name":"andrew-iphone"`) || !strings.Contains(out, `"skipped_mobile":0`) {
		t.Fatalf("include-mobile = %s", out)
	}
}

func TestVersionClaimsDiscoveryOnly(t *testing.T) {
	out := capture(t, func() {
		if code := Run([]string{"version", "--json"}); code != 0 {
			t.Fatalf("version exit = %d", code)
		}
	})
	var v struct {
		APIVersion   int `json:"api_version"`
		Capabilities struct {
			Exec      bool `json:"exec"`
			Machines  bool `json:"machines"`
			Discovery bool `json:"discovery"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatal(err)
	}
	if v.APIVersion != 1 || v.Capabilities.Exec || !v.Capabilities.Machines || !v.Capabilities.Discovery {
		t.Fatalf("version = %s", out)
	}
}

func TestMachinesBadStatusFile(t *testing.T) {
	if code := Run([]string{"--status-file", filepath.Join(t.TempDir(), "nope"), "machines", "--json"}); code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
}

func TestCleanDropsControlAndInvisibleRunes(t *testing.T) {
	if got := clean("ma\x01cmini\u200b"); got != "macmini" {
		t.Fatalf("clean = %q, want macmini", got)
	}
	if got := clean("a\tb\nc"); got != "a b c" {
		t.Fatalf("clean = %q, want %q", got, "a b c")
	}
}
