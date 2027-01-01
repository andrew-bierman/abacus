// Package tailscale is the machines.v1 discovery adapter for Tailscale:
// one out-of-process program, `abacus adapter tailscale`, that lists
// online tailnet peers from `tailscale status --json` and answers the
// public contract verbs. It imports only the standard library: the
// contract types are re-declared here in wire form, so nothing in
// internal/ can import this package and this package never reaches back
// into internal/.
//
// Discovery only: this adapter never runs a command on a peer. Transport
// is the ssh or rex adapter's job.
package tailscale

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"
	"unicode"
)

// Run dispatches one adapter verb: version, doctor or machines.
// Exit 0 even for structured errors, 1 for a failed check, 2 for usage.
func Run(args []string) int {
	bin := ""
	statusFile := ""
	includeMobile := false
	for len(args) > 0 && strings.HasPrefix(args[0], "--") {
		switch {
		case args[0] == "--include-mobile":
			includeMobile = true
			args = args[1:]
		case strings.HasPrefix(args[0], "--tailscale-bin") || strings.HasPrefix(args[0], "--status-file"):
			name, value, ok := strings.Cut(args[0], "=")
			if !ok {
				if len(args) < 2 {
					fmt.Fprintf(os.Stderr, "%s needs a value\n", name)
					return 2
				}
				value = args[1]
				args = args[1:]
			}
			if name == "--tailscale-bin" {
				bin = value
			} else {
				statusFile = value
			}
			args = args[1:]
		default:
			fmt.Fprintf(os.Stderr, "unknown flag: %s\n", args[0])
			return 2
		}
	}
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter tailscale [--tailscale-bin BIN] [--status-file PATH] [--include-mobile] <version|doctor|machines> ...")
		return 2
	}
	switch args[0] {
	case "version":
		return runVersion(args[1:])
	case "doctor":
		return runDoctor(args[1:], bin)
	case "machines":
		return runMachines(args[1:], bin, statusFile, includeMobile)
	default:
		fmt.Fprintf(os.Stderr, "unknown verb: %s\n", args[0])
		return 2
	}
}

func wantJSON(args []string) bool {
	for _, a := range args {
		if a == "--json" || a == "-json" {
			return true
		}
	}
	return false
}

func emit(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return
	}
	fmt.Println(string(b))
}

func tailscaleBin(flag string) string {
	if flag != "" {
		return flag
	}
	if v := os.Getenv("TAILSCALE_BIN"); v != "" {
		return v
	}
	return "tailscale"
}

func runVersion(args []string) int {
	if !wantJSON(args) {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter tailscale version --json")
		return 2
	}
	version := "unknown"
	if out, err := exec.Command(tailscaleBin(""), "version").Output(); err == nil {
		if f := strings.Fields(strings.TrimSpace(string(out))); len(f) > 0 {
			version = f[0]
		}
	}
	emit(map[string]any{
		"version":     version,
		"api_version": 1,
		"capabilities": map[string]any{
			"machines":  true,
			"discovery": true,
			"read_only": true,
		},
	})
	return 0
}

func runDoctor(args []string, bin string) int {
	if !wantJSON(args) {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter tailscale doctor -json")
		return 2
	}
	if _, err := exec.LookPath(tailscaleBin(bin)); err != nil {
		emit([]map[string]any{{"name": "tailscale", "status": "fail", "detail": "tailscale not found on PATH", "fix": "install Tailscale (https://tailscale.com/download)"}})
		return 1
	}
	emit([]map[string]any{{"name": "tailscale", "status": "ok", "detail": "tailscale found on PATH"}})
	return 0
}

func runMachines(args []string, bin, statusFile string, includeMobile bool) int {
	if !wantJSON(args) {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter tailscale machines --json [--include-mobile]")
		return 2
	}
	var raw []byte
	if statusFile != "" {
		b, err := os.ReadFile(statusFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "machines: read %s: %v\n", statusFile, err)
			return 1
		}
		raw = b
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, tailscaleBin(bin), "status", "--json").Output()
		if err != nil || len(out) == 0 {
			emit(map[string]any{"schema_version": 1, "machines": []any{}})
			return 0
		}
		raw = out
	}
	machines, skipped := parseStatusJSON(raw, includeMobile)
	if machines == nil {
		machines = []machine{}
	}
	emit(map[string]any{
		"schema_version": 1,
		"machines":       machines,
		"skipped_mobile": skipped,
	})
	return 0
}

type machine struct {
	Name    string   `json:"name"`
	DNSName string   `json:"dns_name,omitempty"`
	IPs     []string `json:"ips,omitempty"`
	Online  bool     `json:"online"`
	OS      string   `json:"os,omitempty"`
	Source  string   `json:"source,omitempty"`
}

func isMobileOrApplianceOS(osName string) bool {
	switch strings.ToLower(strings.TrimSpace(osName)) {
	case "ios", "android", "tvos", "watchos":
		return true
	default:
		return false
	}
}

// parseStatusJSON turns `tailscale status --json` into machines.v1
// machines: online peers only, self excluded, mobile/appliance OS filtered
// unless includeMobile. Moved out of internal/cli/init.go unchanged in
// behaviour; the caller derives a peer URL from dns_name or the first
// IPv4 in ips, as before.
func parseStatusJSON(raw []byte, includeMobile bool) ([]machine, int) {
	var payload struct {
		Self struct {
			DNSName string `json:"DNSName"`
		} `json:"Self"`
		Peer map[string]struct {
			HostName     string   `json:"HostName"`
			DNSName      string   `json:"DNSName"`
			TailscaleIPs []string `json:"TailscaleIPs"`
			Online       bool     `json:"Online"`
			OS           string   `json:"OS"`
		} `json:"Peer"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, 0
	}
	selfDNS := strings.TrimSuffix(strings.TrimSpace(payload.Self.DNSName), ".")
	var machines []machine
	seen := make(map[string]bool)
	skippedMobile := 0
	for _, p := range payload.Peer {
		if !p.Online {
			continue
		}
		osClean := clean(strings.TrimSpace(p.OS))
		if !includeMobile && isMobileOrApplianceOS(osClean) {
			skippedMobile++
			continue
		}
		dns := strings.TrimSuffix(clean(strings.TrimSpace(p.DNSName)), ".")
		if dns != "" && strings.EqualFold(dns, selfDNS) {
			continue
		}
		name := clean(strings.TrimSpace(p.HostName))
		if name == "" {
			if dns != "" {
				name, _, _ = strings.Cut(dns, ".")
			} else {
				// No DNS name: only a peer with an IPv4 address is usable,
				// as before (the caller builds an http:// URL from it).
				for _, ipStr := range p.TailscaleIPs {
					if ip := net.ParseIP(strings.TrimSpace(ipStr)); ip != nil && ip.To4() != nil {
						name, _, _ = strings.Cut(ip.String(), ".")
						break
					}
				}
			}
		}
		if name == "" || seen[strings.ToLower(name)] {
			continue
		}
		seen[strings.ToLower(name)] = true
		machines = append(machines, machine{
			Name:    name,
			DNSName: dns,
			IPs:     p.TailscaleIPs,
			Online:  true,
			OS:      osClean,
			Source:  "tailscale",
		})
	}
	sort.Slice(machines, func(i, j int) bool { return machines[i].Name < machines[j].Name })
	return machines, skippedMobile
}

// clean drops control and invisible runes, like core.Sanitize: tab, newline
// and carriage return become spaces, every other control rune and every
// format/invisible rune is dropped. Stdlib-only, no internal import.
func clean(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			b.WriteByte(' ')
		case unicode.IsControl(r) || invisible(r):
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// invisible reports characters that print as nothing or reorder what is
// around them: Unicode format characters (Cf) plus the combining grapheme
// joiner and Hangul fillers. Mirrors internal/core/sanitize.go.
func invisible(r rune) bool {
	switch r {
	case 0x034f, 0x115f, 0x1160, 0x3164, 0xffa0:
		return true
	}
	return unicode.Is(unicode.Cf, r)
}
