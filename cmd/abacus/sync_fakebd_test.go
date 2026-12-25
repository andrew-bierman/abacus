//go:build unix

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// A small stateful stand-in for `bd` 1.3.4, so the sync tests run where bd is not installed. The test binary, started
// through a link named "bd", becomes it: only the argv abacus sends (plus init and delete, for the tests' own
// use) is known, and anything else is refused, so a changed argv shows. TestSyncFakeBdAnswersLikeRealBd compares it
// with the real one.
//
// State is kept as embedded Dolt keeps it: immutable files named by their digest, and a manifest that names the
// current one and is replaced in one rename. So a write is seen whole or not at all, and the manifest changes on
// every write and on no read, which is what abacus's change fingerprint rests on.
//
// The folder the link is in is the control folder:
//
//	fault/VERB or fault/VERB@PROJECT  a fault mode for that verb (see the fault constants)
//	events                            one line per call ("call PROJECT ARGV") and per fault reached ("fault MODE VERB")
//	alive                             locked (shared) by every running fake, so a test can tell that none is left
//	stop                              ends every fake that hangs
func init() {
	if filepath.Base(os.Args[0]) == "bd" {
		os.Exit(fakeBdMain(filepath.Dir(os.Args[0]), os.Args[1:]))
	}
}

const (
	faultFail       = "fail"        // exit 1 with a reason, nothing done
	faultMalformed  = "malformed"   // the work is done, the end of the answer lost, and the exit 0
	faultHang       = "hang"        // never answers, nothing done
	faultKill       = "kill"        // dies by a signal, nothing done
	faultCommitHang = "commit-hang" // the work is done, then it never answers
	faultCommitKill = "commit-kill" // the work is done, then it dies by a signal
	faultRace       = "race"        // another writer moves the task to blocked just before the work is done
)

type fakeIssue struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Status      string    `json:"status"`
	Priority    int       `json:"priority"`
	Type        string    `json:"issue_type"`
	CreatedAt   string    `json:"created_at"`
	CreatedBy   string    `json:"created_by"`
	UpdatedAt   string    `json:"updated_at"`
	StartedAt   string    `json:"started_at,omitempty"`
	ClosedAt    string    `json:"closed_at,omitempty"`
	CloseReason string    `json:"close_reason,omitempty"`
	Deps        []fakeDep `json:"dependencies,omitempty"`
}

type fakeDep struct {
	Issue     string `json:"issue_id"`
	DependsOn string `json:"depends_on_id"`
	Type      string `json:"type"`
	CreatedAt string `json:"created_at"`
	CreatedBy string `json:"created_by"`
	Metadata  string `json:"metadata"`
}

type fakeState struct {
	Rev    int         `json:"rev"`
	Next   int         `json:"next"`
	Prefix string      `json:"prefix"`
	Issues []fakeIssue `json:"issues"`
}

func (s *fakeState) find(id string) *fakeIssue {
	for i := range s.Issues {
		if s.Issues[i].ID == id {
			return &s.Issues[i]
		}
	}
	return nil
}

// openBlockers are the unfinished tasks i waits for.
func (s *fakeState) openBlockers(i *fakeIssue) (ids []string) {
	for _, d := range i.Deps {
		if b := s.find(d.DependsOn); b != nil && b.Status != "closed" {
			ids = append(ids, b.ID)
		}
	}
	return ids
}

// fakeBd is one run of the fake.
type fakeBd struct {
	ctl, dir string
	args     []string // the verb and what follows, without -C and --readonly
	readonly bool
	out, err bytes.Buffer
}

func fakeBdMain(ctl string, argv []string) int {
	alive, err := os.OpenFile(filepath.Join(ctl, "alive"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil || syscall.Flock(int(alive.Fd()), syscall.LOCK_SH) != nil {
		fmt.Fprintln(os.Stderr, "fake bd: no control folder")
		return 70
	}
	defer alive.Close()
	b := &fakeBd{ctl: ctl, args: argv}
	b.dir, _ = os.Getwd()
	if len(b.args) > 1 && b.args[0] == "-C" {
		b.dir, b.args = b.args[1], b.args[2:]
	}
	if len(b.args) > 0 && b.args[0] == "--readonly" {
		b.readonly, b.args = true, b.args[1:]
	}
	if len(b.args) == 0 {
		return 64
	}
	verb := b.args[0]
	b.event("call " + filepath.Base(b.dir) + " " + strings.Join(b.args, " "))
	mode := b.fault(verb)
	if mode != "" {
		b.event("fault " + mode + " " + verb)
	}
	switch mode {
	case faultFail:
		fmt.Fprintln(os.Stderr, "Error: database is locked by another process")
		return 1
	case faultHang:
		return b.hang()
	case faultKill:
		return killSelf()
	case faultRace:
		_ = b.change(func(s *fakeState) error {
			if i := s.find(b.args[1]); i != nil {
				i.Status = "blocked"
			}
			return nil
		})
	}
	code := b.run(verb)
	switch mode {
	case faultCommitHang:
		b.event("committed " + verb)
		return b.hang()
	case faultCommitKill:
		return killSelf()
	case faultMalformed:
		b.out.Truncate(max(0, b.out.Len()-10)) // inside the last record: cut between two, it would be a shorter tracker
	}
	_, _ = os.Stderr.Write(b.err.Bytes())
	_, _ = os.Stdout.Write(b.out.Bytes())
	return code
}

func killSelf() int {
	_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
	select {}
}

// hang waits until the test ends (or its folder is gone), never on its own account: a fake that abacus left
// behind stays, so the test that looks for one finds it.
func (b *fakeBd) hang() int {
	for {
		if _, err := os.Stat(filepath.Join(b.ctl, "stop")); err == nil {
			return 1
		}
		if _, err := os.Stat(b.ctl); err != nil {
			return 1
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (b *fakeBd) event(line string) {
	f, err := os.OpenFile(filepath.Join(b.ctl, "events"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, _ = f.WriteString(line + "\n") // one write: whole lines, whoever else appends
		_ = f.Close()
	}
}

func (b *fakeBd) fault(verb string) string {
	for _, n := range []string{verb + "@" + filepath.Base(b.dir), verb} {
		if m, err := os.ReadFile(filepath.Join(b.ctl, "fault", n)); err == nil {
			return string(m)
		}
	}
	return ""
}

// ---- the store ----

func (b *fakeBd) store() string {
	return filepath.Join(b.dir, ".beads", "embeddeddolt", "tt", ".dolt", "noms")
}

func (b *fakeBd) load() (*fakeState, error) {
	man, err := os.ReadFile(filepath.Join(b.store(), "manifest"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errors.New("no beads database found")
	} else if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(filepath.Join(b.store(), strings.Split(string(man), ":")[2]))
	if err != nil {
		return nil, err
	}
	var s fakeState
	return &s, json.Unmarshal(raw, &s)
}

func (b *fakeBd) save(s *fakeState) error {
	s.Rev++
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	root := hex.EncodeToString(sum[:16])
	if err := os.WriteFile(filepath.Join(b.store(), root), raw, 0o600); err != nil {
		return err
	}
	tmp := filepath.Join(b.store(), "manifest.new")
	if err := os.WriteFile(tmp, []byte("5:__DOLT__:"+root+":"+strings.Repeat("0", 32)), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(b.store(), "manifest"))
}

// change runs f on the current state and commits what it leaves, one writer at a time. An error commits nothing.
func (b *fakeBd) change(f func(*fakeState) error) error {
	lock, err := os.OpenFile(filepath.Join(b.store(), "LOCK"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return errors.New("no beads database found")
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	s, err := b.load()
	if err != nil {
		return err
	}
	if err := f(s); err != nil {
		return err
	}
	return b.save(s)
}

// ---- the verbs ----

func (b *fakeBd) json(v any) int {
	e := json.NewEncoder(&b.out)
	e.SetIndent("", "  ")
	_ = e.Encode(v)
	return 0
}

func (b *fakeBd) fail(code int, format string, a ...any) int {
	fmt.Fprintf(&b.err, format+"\n", a...)
	return code
}

// flags splits what follows the verb into plain words and --name=value flags; a flag not in known is refused.
func (b *fakeBd) flags(known ...string) (words []string, f map[string]string, ok bool) {
	f = map[string]string{}
	for _, a := range b.args[1:] {
		name, val, _ := strings.Cut(a, "=")
		switch {
		case !strings.HasPrefix(a, "--"):
			words = append(words, a)
		case slices.Contains(known, name):
			f[name] = val
		default:
			return nil, nil, false
		}
	}
	return words, f, true
}

func fakeNow() string { return time.Now().UTC().Format(time.RFC3339) }

func (b *fakeBd) run(verb string) int {
	line := strings.Join(b.args, " ")
	switch line {
	case "version --json":
		return b.json(map[string]any{"schema_version": 1, "version": "1.3.4"})
	case "export":
		return b.export()
	}
	if verb == "show" {
		return b.show()
	}
	unknown := func() int { return b.fail(64, "fake bd: unknown command: %s", line) }
	if b.readonly {
		return unknown()
	}
	switch verb {
	case "init":
		return b.init()
	case "create":
		words, f, ok := b.flags("--json", "--title", "--priority")
		if !ok || len(words) > 0 || f["--title"] == "" {
			return unknown()
		}
		return b.create(f)
	case "update":
		words, f, ok := b.flags("--json", "--title", "--priority", "--status", "--if-status")
		if !ok || len(words) != 1 {
			return unknown()
		}
		return b.update(words[0], f)
	case "close", "delete":
		words, f, ok := b.flags("--json", "--reason", "--force")
		if !ok || len(words) != 1 {
			return unknown()
		}
		return b.end(verb, words[0], f["--reason"])
	case "dep":
		words, _, ok := b.flags("--json")
		if !ok || len(words) != 3 || words[0] != "add" {
			return unknown()
		}
		return b.depAdd(words[1], words[2])
	}
	return unknown()
}

func (b *fakeBd) init() int {
	if err := os.MkdirAll(b.store(), 0o700); err != nil {
		return b.fail(1, "Error: %v", err)
	}
	meta := `{"database":"dolt","backend":"dolt","dolt_mode":"embedded","dolt_database":"tt"}`
	if err := os.WriteFile(filepath.Join(b.dir, ".beads", "metadata.json"), []byte(meta), 0o600); err != nil {
		return b.fail(1, "Error: %v", err)
	}
	if err := b.save(&fakeState{Prefix: "tt"}); err != nil {
		return b.fail(1, "Error: %v", err)
	}
	return 0
}

func (b *fakeBd) create(f map[string]string) int {
	i := fakeIssue{Title: f["--title"], Status: "open", Priority: 2, Type: "task", CreatedAt: fakeNow(), CreatedBy: os.Getenv("BEADS_ACTOR")}
	i.UpdatedAt = i.CreatedAt
	if p, ok := f["--priority"]; ok {
		i.Priority, _ = strconv.Atoi(p)
	}
	if err := b.change(func(s *fakeState) error {
		s.Next++
		i.ID = fmt.Sprintf("%s-f%02d", s.Prefix, s.Next)
		s.Issues = append(s.Issues, i)
		return nil
	}); err != nil {
		return b.fail(1, "Error: %v", err)
	}
	return b.json(struct {
		fakeIssue
		Schema int `json:"schema_version"`
	}{i, 1})
}

// answer is the issue as a write prints it: a list of one, without its dependencies.
func (b *fakeBd) answer(i fakeIssue) int {
	i.Deps = nil
	return b.json([]fakeIssue{i})
}

var errFakeGuard = errors.New("status mismatch")

func (b *fakeBd) update(id string, f map[string]string) int {
	var got fakeIssue
	was := ""
	err := b.change(func(s *fakeState) error {
		i := s.find(id)
		if i == nil {
			return fs.ErrNotExist
		}
		if want, ok := f["--if-status"]; ok && i.Status != want {
			was = i.Status
			return errFakeGuard
		}
		if v, ok := f["--title"]; ok {
			i.Title = v
		}
		if v, ok := f["--priority"]; ok {
			i.Priority, _ = strconv.Atoi(v)
		}
		i.UpdatedAt = fakeNow()
		if v, ok := f["--status"]; ok {
			i.Status = v
			if v == "in_progress" && i.StartedAt == "" {
				i.StartedAt = i.UpdatedAt
			}
		}
		got = *i
		return nil
	})
	switch {
	case errors.Is(err, errFakeGuard):
		why := fmt.Sprintf("status mismatch: %s has status %q, expected %q", id, was, f["--if-status"])
		raw, _ := json.Marshal(map[string]any{"error": "1 of 1 issues failed to update", "schema_version": 1,
			"failed": []any{map[string]any{"id": id, "error": "updating issue: " + why, "guard_mismatch": true}}})
		b.fail(13, "Error updating %s: %s\n%s", id, why, raw)
		return 13
	case errors.Is(err, fs.ErrNotExist):
		return b.fail(1, "Error: no issue found matching %q", id)
	case err != nil:
		return b.fail(1, "Error: %v", err)
	}
	return b.answer(got)
}

// end is close and delete.
func (b *fakeBd) end(verb, id, reason string) int {
	var got fakeIssue
	var held []string
	edges := 0
	errStop := errors.New("nothing to commit")
	err := b.change(func(s *fakeState) error {
		i := s.find(id)
		if i == nil {
			return fs.ErrNotExist
		}
		switch verb {
		case "close":
			if i.Status == "closed" {
				got = *i
				return errStop
			}
			if held = s.openBlockers(i); len(held) > 0 {
				return errStop
			}
			i.UpdatedAt = fakeNow()
			i.Status, i.ClosedAt, i.CloseReason = "closed", i.UpdatedAt, reason
			if reason == "" {
				i.CloseReason = "Closed"
			}
		case "delete":
			s.Issues = slices.DeleteFunc(s.Issues, func(x fakeIssue) bool { return x.ID == id })
			for j := range s.Issues {
				n := len(s.Issues[j].Deps)
				s.Issues[j].Deps = slices.DeleteFunc(s.Issues[j].Deps, func(d fakeDep) bool { return d.DependsOn == id })
				edges += n - len(s.Issues[j].Deps)
			}
			return nil
		}
		got = *i
		return nil
	})
	switch {
	case len(held) > 0:
		return b.fail(1, "cannot close blocked issue: %s is blocked by [%s] (use --force to override)", id, strings.Join(held, " "))
	case errors.Is(err, fs.ErrNotExist):
		return b.fail(1, "Error: no issue found matching %q", id)
	case err != nil && !errors.Is(err, errStop):
		return b.fail(1, "Error: %v", err)
	case verb == "delete":
		return b.json(map[string]any{"deleted": id, "dependencies_removed": edges, "references_updated": 0, "schema_version": 1})
	}
	return b.answer(got)
}

func (b *fakeBd) depAdd(id, on string) int {
	err := b.change(func(s *fakeState) error {
		i := s.find(id)
		if i == nil || s.find(on) == nil {
			return fs.ErrNotExist
		}
		i.Deps = append(i.Deps, fakeDep{Issue: id, DependsOn: on, Type: "blocks", CreatedAt: fakeNow(), CreatedBy: os.Getenv("BEADS_ACTOR"), Metadata: "{}"})
		return nil
	})
	if err != nil {
		return b.fail(1, "Error: %v", err)
	}
	return b.json(map[string]any{"depends_on_id": on, "issue_id": id, "schema_version": 1, "status": "added", "type": "blocks"})
}

type fakeCounts struct {
	Deps       int `json:"dependency_count"`
	Dependents int `json:"dependent_count"`
	Comments   int `json:"comment_count"`
}

func (s *fakeState) counts(i *fakeIssue) (c fakeCounts) {
	c.Deps = len(i.Deps)
	for _, o := range s.Issues {
		for _, d := range o.Deps {
			if d.DependsOn == i.ID {
				c.Dependents++
			}
		}
	}
	return c
}

func (b *fakeBd) export() int {
	s, err := b.load()
	if err != nil {
		return b.fail(1, "Error: %v", err)
	}
	e := json.NewEncoder(&b.out)
	for n := range s.Issues {
		_ = e.Encode(struct {
			Kind string `json:"_type"`
			fakeIssue
			fakeCounts
		}{"issue", s.Issues[n], s.counts(&s.Issues[n])})
	}
	return 0
}

func (b *fakeBd) show() int {
	if !b.readonly || len(b.args) != 3 || b.args[2] != "--json" {
		return b.fail(64, "fake bd: unknown command: %s", strings.Join(b.args, " "))
	}
	s, err := b.load()
	if err != nil {
		return b.fail(1, "Error: %v", err)
	}
	id := b.args[1]
	i := s.find(id)
	if i == nil {
		b.json(map[string]any{"error": "no issues found matching the provided IDs", "schema_version": 1,
			"hint": "some IDs may reference deleted/purged records with no trace left in the live database — try 'bd history <id>' to check"})
		return b.fail(1, "Issue %s not found\nHint: this ID may have never existed, or may reference a deleted/purged record with no trace left in the live database — try 'bd history %s'", id, id)
	}
	type linked struct {
		fakeIssue
		Kind string `json:"dependency_type"`
	}
	var deps []linked
	for _, d := range i.Deps {
		if on := s.find(d.DependsOn); on != nil {
			l := linked{*on, d.Type}
			l.Deps = nil
			deps = append(deps, l)
		}
	}
	one := struct {
		fakeIssue
		Linked []linked `json:"dependencies,omitempty"` // shadows the plain edges
		fakeCounts
		Revision string `json:"revision"`
	}{*i, deps, s.counts(i), strconv.Itoa(s.Rev)}
	return b.json([]any{one})
}
