package cli

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
	"github.com/andrew-bierman/abacus/internal/probes"
)

const upUsage = "usage: up [--config PATH] [--listen ADDR] [--token-env VAR] [--ttl DURATION] [--no-qr] [--once] [--json]\n\n" +
	"Starts the host HTTP probe server serving TTL-cached abacus.quota.v1 and abacus.spend.v1 JSON, and prints the pairing URL + QR code.\n"

func runUp(rest []string, d Deps) int {
	fs := newFlagSet("up")
	fs.SetOutput(d.Err)
	asJSON := jsonBool(d, fs, "print JSON")
	cfgPath := fs.String("config", "", "path to declarative config.toml")
	listen := fs.String("listen", "", "listen address (default from config.toml or 127.0.0.1:8443)")
	tokenEnv := fs.String("token-env", "", "env var holding optional bearer token")
	ttl := fs.Duration("ttl", 60*time.Second, "probe cache TTL")
	noQR := fs.Bool("no-qr", false, "omit pairing QR code")
	once := fs.Bool("once", false, "start, print pairing info, and exit immediately")
	if fs.Parse(rest) != nil {
		return core.ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprint(d.Err, upUsage)
		return core.ExitUsage
	}

	resolvedListen := strings.TrimSpace(*listen)
	resolvedTokenEnv := strings.TrimSpace(*tokenEnv)
	resolvedPath := strings.TrimSpace(*cfgPath)
	if resolvedPath == "" {
		if p, err := core.DefaultDeclarativeConfigPath(); err == nil {
			if _, statErr := os.Stat(p); statErr == nil {
				resolvedPath = p
			}
		}
	}
	if resolvedPath != "" {
		cfg, err := core.LoadDeclarativeConfig(resolvedPath)
		if err != nil {
			fmt.Fprintf(d.Err, "up: load %s: %v\n", core.Sanitize(resolvedPath), err)
			return core.ExitFail
		}
		if resolvedListen == "" && cfg.Hub.Listen != "" {
			resolvedListen = cfg.Hub.Listen
		}
		if resolvedTokenEnv == "" && cfg.Hub.TokenEnv != "" {
			resolvedTokenEnv = cfg.Hub.TokenEnv
		}
	}
	if resolvedListen == "" {
		resolvedListen = "127.0.0.1:8443"
	}

	var bearer string
	if resolvedTokenEnv != "" {
		bearer = d.getenv(resolvedTokenEnv)
	}

	hostname, _ := os.Hostname()
	srv := probes.NewHostServer(probes.HostServerConfig{
		Host:        hostname,
		ListenAddr:  resolvedListen,
		BearerToken: bearer,
		DefaultTTL:  *ttl,
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	boundAddr, shutdown, err := srv.Start(ctx)
	if err != nil {
		fmt.Fprintf(d.Err, "up: %v\n", err)
		return core.ExitFail
	}
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = shutdown(shutCtx)
	}()

	pairURL := buildPairingURL(boundAddr)
	if *asJSON {
		jsonOut(d.Out, struct {
			URL       string   `json:"url"`
			Listen    string   `json:"listen"`
			Host      string   `json:"host"`
			TokenEnv  string   `json:"token_env,omitempty"`
			AuthSet   bool     `json:"auth_set"`
			Endpoints []string `json:"endpoints"`
		}{
			URL:       pairURL,
			Listen:    boundAddr,
			Host:      hostname,
			TokenEnv:  resolvedTokenEnv,
			AuthSet:   bearer != "",
			Endpoints: []string{"/healthz", "/quota", "/spend"},
		})
	} else {
		fmt.Fprintf(d.Out, "Serving probes on %s (pairing URL: %s)\n", boundAddr, pairURL)
		fmt.Fprintf(d.Out, "  Endpoints: %s/quota  %s/spend  %s/healthz\n", pairURL, pairURL, pairURL)
		if bearer != "" {
			fmt.Fprintf(d.Out, "  Auth: bearer token from $%s\n", resolvedTokenEnv)
		}
		if !*noQR {
			fmt.Fprintf(d.Out, "\nScan to pair host:\n%s", probes.RenderPairingQR(pairURL))
		}
	}

	if *once {
		return core.ExitOK
	}

	<-ctx.Done()
	return core.ExitOK
}

func buildPairingURL(boundAddr string) string {
	host, port, err := net.SplitHostPort(boundAddr)
	if err != nil {
		return "http://" + boundAddr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		if tsIP := tailscaleIPv4(); tsIP != "" {
			host = tsIP
		} else if lanIP := firstLANIPv4(); lanIP != "" {
			host = lanIP
		} else {
			host = "127.0.0.1"
		}
	}
	return "http://" + net.JoinHostPort(host, port)
}

func tailscaleIPv4() string {
	if _, err := exec.LookPath("tailscale"); err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tailscale", "ip", "-4").Output()
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	if ip := net.ParseIP(line); ip != nil && ip.To4() != nil {
		return ip.String()
	}
	return ""
}

func firstLANIPv4() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet.IP.IsLoopback() {
			continue
		}
		if v4 := ipNet.IP.To4(); v4 != nil {
			return v4.String()
		}
	}
	return ""
}
