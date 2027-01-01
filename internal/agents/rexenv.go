package agents

import (
	"bytes"
	"encoding/binary"
	"regexp"
	"strings"
)

// The two variables read from an agent's process environment; everything else in it is dropped unread.
const (
	// Rex exports REX_BLOCK, the id of the block, into every terminal it starts.
	rexBlockVar = "REX_BLOCK="
	// Omnigent gives each agent it starts the id of its own session.
	omnigentSessionVar = "OMNIGENT_TERMINAL_LAUNCH_SESSION_ID="
)

// maxEnviron bounds how much of a process's arguments and environment is read.
const maxEnviron = 1 << 20

var (
	rexBlockRE        = regexp.MustCompile(`^block:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	omnigentSessionRE = regexp.MustCompile(`^[0-9A-Za-z_-]{8,64}$`)
)

// rexBlockOf finds REX_BLOCK in NUL-separated NAME=VALUE entries. A value that is not exactly a Rex
// block id is dropped, since it is later put in a command line a person copies.
func rexBlockOf(environ []byte) string { return envValue(environ, rexBlockVar, rexBlockRE) }

// omnigentSessionOf finds the Omnigent session a process was started for, or "".
func omnigentSessionOf(environ []byte) string {
	return envValue(environ, omnigentSessionVar, omnigentSessionRE)
}

// envValue is the first value of the variable, dropped unless it is exactly of the shape expected.
func envValue(environ []byte, name string, shape *regexp.Regexp) string {
	for len(environ) > 0 {
		var kv []byte
		kv, environ, _ = bytes.Cut(environ, []byte{0})
		if v, ok := bytes.CutPrefix(kv, []byte(name)); ok {
			if shape.Match(v) {
				return string(v)
			}
			return ""
		}
	}
	return ""
}

// procargsEnviron returns the environment part of macOS's kern.procargs2 buffer: argc, the executable
// path, NUL padding, argc arguments, then the environment. An argument that looks like REX_BLOCK= is
// skipped with the others, never taken for the variable.
func procargsEnviron(buf []byte) []byte {
	if len(buf) < 4 {
		return nil
	}
	argc := int(int32(binary.LittleEndian.Uint32(buf)))
	_, rest, ok := bytes.Cut(buf[4:], []byte{0})
	if !ok || argc < 0 {
		return nil
	}
	rest = bytes.TrimLeft(rest, "\x00")
	for ; argc > 0; argc-- {
		if _, rest, ok = bytes.Cut(rest, []byte{0}); !ok {
			return nil
		}
	}
	return rest
}

// launchedSession is the Omnigent session a process is. What an agent starts inherits the variable, so
// an agent below another one of the same session is not that session but something it runs.
func launchedSession(pid int, procs map[int]Proc) string {
	id := procs[pid].OmnigentSession
	if id == "" {
		return ""
	}
	for cur, i := procs[pid].PPID, 0; cur > 1 && i < 16; i++ {
		if procs[cur].OmnigentSession == id {
			return ""
		}
		cur = procs[cur].PPID
	}
	return id
}

// inRexBlock reports whether the Rex server is a process's ancestor with no tmux, screen or zellij
// between them. REX_BLOCK is otherwise only inherited (from a multiplexer's server, or by something
// launched from a block and since detached, such as an editor with its own terminals) and says
// nothing about where the agent is shown.
func inRexBlock(pid int, procs map[int]Proc) bool {
	for cur, i := procs[pid].PPID, 0; cur > 1 && i < 16; i++ {
		name := strings.ToLower(procs[cur].Name)
		if name == "rex" {
			return true
		}
		if strings.HasPrefix(name, "tmux") || name == "screen" || strings.HasPrefix(name, "zellij") {
			return false
		}
		cur = procs[cur].PPID
	}
	return false
}
