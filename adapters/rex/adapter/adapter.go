// Package rex is the machines.v1 transport adapter for Rex: one
// out-of-process program, `abacus adapter rex`, that runs one command on
// one machine through `rex -S <host> run --wait` and answers the public
// contract verbs. It imports only the standard library: the contract types
// are re-declared here in wire form, so nothing in internal/ can import
// this package and this package never reaches back into internal/.
//
// This is transport only. Rex's probe cards and session handling stay in
// internal/rex (follow-up: move them behind the status-cards contract).
package rex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Run dispatches one adapter verb: version, doctor or exec.
// Exit 0 even for a non-zero remote exit (the exit is in the document),
// 1 when the transport itself failed, 2 for usage.
func Run(args []string) int {
	bin := ""
	for len(args) > 0 && strings.HasPrefix(args[0], "--rex-") {
		name, value, ok := strings.Cut(args[0], "=")
		if !ok {
			if len(args) < 2 {
				fmt.Fprintf(os.Stderr, "%s needs a value\n", name)
				return 2
			}
			value = args[1]
			args = args[1:]
		}
		if name != "--rex-bin" {
			fmt.Fprintf(os.Stderr, "unknown flag: %s\n", name)
			return 2
		}
		bin = value
		args = args[1:]
	}
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter rex [--rex-bin BIN] <version|doctor|exec> ...")
		return 2
	}
	switch args[0] {
	case "version":
		return runVersion(args[1:])
	case "doctor":
		return runDoctor(args[1:])
	case "exec":
		return runExec(args[1:], bin)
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

func rexBin(flag string) string {
	if flag != "" {
		return flag
	}
	if v := os.Getenv("REX_BIN"); v != "" {
		return v
	}
	return "rex"
}

// Same host rule as the ssh adapter and internal/core.ValidHandoffHost:
// name, user@name or name:port, never a leading dash, space or shell
// metacharacter. Duplicated so this package stays stdlib-only.
var hostRE = regexp.MustCompile(`^(?:[A-Za-z0-9_][A-Za-z0-9._-]{0,31}@)?` +
	`[A-Za-z0-9](?:[A-Za-z0-9_-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9_-]*[A-Za-z0-9])?)*` +
	`(?::([0-9]{1,5}))?$`)

func validHost(host string) bool {
	m := hostRE.FindStringSubmatch(host)
	if m == nil || len(host) > 253 {
		return false
	}
	if m[1] != "" {
		if port, _ := strconv.Atoi(m[1]); port < 1 || port > 65535 {
			return false
		}
	}
	return true
}

func runVersion(args []string) int {
	if !wantJSON(args) {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter rex version --json")
		return 2
	}
	version := "unknown"
	if out, err := exec.Command(rexBin(""), "version", "--json").Output(); err == nil {
		var v struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(out, &v) == nil && v.Version != "" {
			version = v.Version
		}
	}
	emit(map[string]any{
		"version":     version,
		"api_version": 1,
		"capabilities": map[string]any{
			"exec":      true,
			"read_only": true,
		},
	})
	return 0
}

func runDoctor(args []string) int {
	if !wantJSON(args) {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter rex doctor -json")
		return 2
	}
	if _, err := exec.LookPath(rexBin("")); err != nil {
		emit([]map[string]any{{"name": "rex", "status": "fail", "detail": "rex not found on PATH", "fix": "install Rex (https://www.superlogical.com/rex)"}})
		return 1
	}
	emit([]map[string]any{{"name": "rex", "status": "ok", "detail": "rex found on PATH"}})
	return 0
}

// runExec runs argv on host through `rex -S <host> --autostart=false run
// --wait -- <argv...>`, as an argument list, never a shell. --autostart=false
// keeps the call from starting a server; --wait returns the child's exit
// status. The host is validated before it reaches -S.
func runExec(args []string, bin string) int {
	for len(args) > 0 && (args[0] == "--json" || args[0] == "-json") {
		args = args[1:]
	}
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter rex exec [--json] <host> -- <argv...>")
		return 2
	}
	host := args[0]
	if !validHost(host) {
		fmt.Fprintf(os.Stderr, "exec: invalid host %q (no leading dash, spaces or shell metacharacters)\n", host)
		return 2
	}
	rest := args[1:]
	if len(rest) == 0 || rest[0] != "--" {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter rex exec [--json] <host> -- <argv...>")
		return 2
	}
	argv := rest[1:]
	if len(argv) == 0 {
		fmt.Fprintln(os.Stderr, "exec: no command after --")
		return 2
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, rexBin(bin), "-S", host, "--autostart=false", "run", "--wait", "--")
	cmd.Args = append(cmd.Args, argv...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	exit := 0
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			emit(map[string]any{
				"schema_version": 1, "host": host, "argv": argv, "exit": 127,
				"stdout": stdout.String(), "stderr": stderr.String() + err.Error(),
				"duration_ms": time.Since(start).Milliseconds(),
			})
			return 1
		}
		exit = ee.ExitCode()
	}
	emit(map[string]any{
		"schema_version": 1, "host": host, "argv": argv, "exit": exit,
		"stdout": stdout.String(), "stderr": stderr.String(),
		"duration_ms": time.Since(start).Milliseconds(),
	})
	return 0
}
