// Package ssh is the machines.v1 transport adapter for OpenSSH: one
// out-of-process program, `abacus adapter ssh`, that runs one command on
// one machine and answers the public contract verbs. It imports only the
// standard library: the contract types are re-declared here in wire form,
// so nothing in internal/ can import this package and this package never
// reaches back into internal/.
package ssh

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
	for len(args) > 0 && strings.HasPrefix(args[0], "--ssh-") {
		name, value, ok := strings.Cut(args[0], "=")
		if !ok {
			if len(args) < 2 {
				fmt.Fprintf(os.Stderr, "%s needs a value\n", name)
				return 2
			}
			value = args[1]
			args = args[1:]
		}
		if name != "--ssh-bin" {
			fmt.Fprintf(os.Stderr, "unknown flag: %s\n", name)
			return 2
		}
		bin = value
		args = args[1:]
	}
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter ssh [--ssh-bin BIN] <version|doctor|exec> ...")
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

func sshBin(flag string) string {
	if flag != "" {
		return flag
	}
	if v := os.Getenv("SSH_BIN"); v != "" {
		return v
	}
	return "ssh"
}

// A host is a name, user@name or name:port: dot-separated labels of letters,
// digits, hyphens and underscores, an optional user that does not start with
// a dash, and an optional port 1-65535. Never a leading dash (it would be
// read as another option), a space, a bracketed address or any shell
// metacharacter. The same rule internal/core.ValidHandoffHost enforces for
// rex -S, duplicated here so this package stays stdlib-only.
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
		fmt.Fprintln(os.Stderr, "usage: abacus adapter ssh version --json")
		return 2
	}
	version := "unknown"
	if out, err := exec.Command(sshBin(""), "-V").CombinedOutput(); err == nil {
		if f := strings.Fields(strings.TrimSpace(string(out))); len(f) > 0 {
			version = f[0]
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
		fmt.Fprintln(os.Stderr, "usage: abacus adapter ssh doctor -json")
		return 2
	}
	if _, err := exec.LookPath(sshBin("")); err != nil {
		emit([]map[string]any{{"name": "ssh", "status": "fail", "detail": "ssh not found on PATH", "fix": "install OpenSSH client (ssh)"}})
		return 1
	}
	emit([]map[string]any{{"name": "ssh", "status": "ok", "detail": "ssh found on PATH"}})
	return 0
}

// runExec runs argv on host through ssh, as an argument list, never a
// shell: the host is validated, then passed after `--`, and the remote
// argv follows it verbatim. `--json` (before the host) only selects the
// document form; the answer is always JSON.
func runExec(args []string, bin string) int {
	jsonFlag := false
	for len(args) > 0 && (args[0] == "--json" || args[0] == "-json") {
		jsonFlag = true
		args = args[1:]
	}
	_ = jsonFlag
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter ssh exec [--json] <host> -- <argv...>")
		return 2
	}
	host := args[0]
	if !validHost(host) {
		fmt.Fprintf(os.Stderr, "exec: invalid host %q (no leading dash, spaces or shell metacharacters)\n", host)
		return 2
	}
	rest := args[1:]
	if len(rest) == 0 || rest[0] != "--" {
		fmt.Fprintln(os.Stderr, "usage: abacus adapter ssh exec [--json] <host> -- <argv...>")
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
	cmd := exec.CommandContext(ctx, sshBin(bin), "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "--", host)
	cmd.Args = append(cmd.Args, argv...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	exit := 0
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			// ssh itself could not run (missing binary, timeout): report
			// the transport failure, exit 1, and keep the document.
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
