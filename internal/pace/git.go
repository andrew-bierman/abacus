package pace

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/andrew-bierman/abacus/internal/core"
)

// MaxHistory bounds how many commits git log may return. Hitting it marks the report partial.
const MaxHistory = 40000

// gitTimeout bounds one read-only git invocation.
const gitTimeout = 20 * time.Second

// maxGitOutput bounds what is kept from git. Forty thousand commits with subjects fit comfortably.
const maxGitOutput = 64 << 20

var (
	repairRE    = regexp.MustCompile(`(?i)^(?:(?:merge )?(?:branch |pull request #\d+ from \S+?/)?['"]?(?:hot|bug)?fix(?:es|ed)?\b|revert\b)`)
	revertRE    = regexp.MustCompile(`(?i)^revert\b`)
	prRE        = regexp.MustCompile(`(?i)^merge (?:pull request|pr) #\d+|\(#\d+\)\s*$`)
	shortcodeRE = regexp.MustCompile(`^(:[A-Za-z0-9_+-]+:)(?:\s+(.*))?$`)
)

// stripLeadingGitmoji strips one or more leading Gitmoji tokens (Unicode emoji symbols or
// :shortcode: markers) followed by whitespace, returning the normalized emoji tokens and the
// remaining subject text. Plain ASCII or letter-prefixed subjects return immediately with no copy.
func stripLeadingGitmoji(subject string) (tokens []string, rest string) {
	s := strings.TrimSpace(subject)
	for s != "" {
		if s[0] == ':' {
			m := shortcodeRE.FindStringSubmatch(s)
			if m == nil {
				break
			}
			tokens = append(tokens, strings.ToLower(m[1]))
			s = strings.TrimSpace(m[2])
			continue
		}
		r, _ := utf8.DecodeRuneInString(s)
		if r < 0x80 || !unicode.Is(unicode.So, r) {
			break
		}
		i := 0
		for i < len(s) {
			rn, sz := utf8.DecodeRuneInString(s[i:])
			if unicode.IsSpace(rn) {
				break
			}
			if !isGitmojiRune(rn) {
				return tokens, s
			}
			i += sz
		}
		// Require whitespace (or end of string) after the emoji token so a symbol glued to a word is left alone.
		if i < len(s) {
			rn, _ := utf8.DecodeRuneInString(s[i:])
			if !unicode.IsSpace(rn) {
				break
			}
		}
		tok := strings.Map(func(r rune) rune {
			if r == '\uFE0E' || r == '\uFE0F' {
				return -1
			}
			return r
		}, s[:i])
		if tok != "" {
			tokens = append(tokens, tok)
		}
		s = strings.TrimSpace(s[i:])
	}
	return tokens, s
}

func isGitmojiRune(r rune) bool {
	if unicode.Is(unicode.So, r) {
		return true
	}
	// Variation selectors, zero-width joiner, combining enclosing keycap, and skin-tone modifiers.
	return r == '\uFE0E' || r == '\uFE0F' || r == '\u200D' || r == '\u20E3' ||
		(r >= 0x1F3FB && r <= 0x1F3FF)
}

func isRevertSubject(subject string) bool {
	tokens, rest := stripLeadingGitmoji(subject)
	for _, tok := range tokens {
		if tok == "⏪" || tok == ":rewind:" {
			return true
		}
	}
	return revertRE.MatchString(rest)
}

func isRepairSubject(subject string) bool {
	if isRevertSubject(subject) {
		return true
	}
	tokens, rest := stripLeadingGitmoji(subject)
	for _, tok := range tokens {
		switch tok {
		case "🐛", "🩹", "🚑", ":bug:", ":adhesive_bandage:", ":ambulance:":
			return true
		}
	}
	return repairRE.MatchString(rest)
}

// safeGitPrefix turns off everything a repository's own configuration could make git run or write:
// fsmonitor, hooks, optional locks, untracked cache, external ssh commands and pagers. -C selects
// the repository and the arguments after it are always plain read verbs with --end-of-options.
func safeGitPrefix(dir string) []string {
	return []string{
		"--no-pager",
		"--no-optional-locks",
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=/dev/null",
		"-c", "core.untrackedCache=false",
		"-c", "core.sshCommand=false",
		"-c", "core.pager=cat",
		"-C", dir,
	}
}

// safeGitEnv is the only GIT_* state a git child sees. Every inherited GIT_* variable is dropped
// first so GIT_DIR, GIT_WORK_TREE, GIT_CONFIG_*, GIT_OBJECT_DIRECTORY and friends from the caller's
// shell cannot steer the read at another repository or external program.
var safeGitEnv = []string{
	"GIT_TERMINAL_PROMPT=0",
	"GIT_NO_LAZY_FETCH=1",
	"GIT_ALLOW_PROTOCOL=none",
	"GIT_ATTR_NOSYSTEM=1",
	"GIT_OPTIONAL_LOCKS=0",
	"GIT_CONFIG_NOSYSTEM=1",
	"GIT_PAGER=cat",
}

func scrubGitEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, e := range env {
		name, _, _ := strings.Cut(e, "=")
		if strings.HasPrefix(name, "GIT_") {
			continue
		}
		out = append(out, e)
	}
	return out
}

func sanitizedGitEnv(env []string) []string {
	out := scrubGitEnv(env)
	return append(out, safeGitEnv...)
}

// safeGitEnvFor adds a ceiling on repo discovery so a plain directory that is not a repository
// cannot silently read a repository above it.
func safeGitEnvFor(repo string) []string {
	out := append([]string{}, safeGitEnv...)
	if repo != "" {
		out = append(out, "GIT_CEILING_DIRECTORIES="+filepath.Dir(repo))
	}
	return out
}

type gitCLI struct {
	bin string
	dir string
	run core.Runner
}

func (g gitCLI) runGit(ctx context.Context, args ...string) ([]byte, int, error) {
	argv := append(safeGitPrefix(g.dir), args...)
	return g.run.Run(ctx, g.bin, argv...)
}

// Analyze reads the repository's main line, computes the last fourteen days of flow metrics and
// evaluates limits. Missing git, a repository with no history, and an unreadable explicit limits
// file return an error; the returned Report is still populated with schema, repo, generated_at,
// available=false and the error text so a JSON caller can print it.
func Analyze(ctx context.Context, opts Options) (Report, error) {
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	repo := strings.TrimSpace(opts.Repo)
	if repo == "" {
		repo = "."
	}
	if abs, err := filepath.Abs(repo); err == nil {
		repo = abs
	} else {
		repo = filepath.Clean(repo)
	}
	rep := Report{
		SchemaVersion: SchemaVersion,
		Repo:          repo,
		GeneratedAt:   now.Format(time.RFC3339),
		Days:          make([]int, Days),
		Alerts:        []Alert{},
		Limits:        []LimitResult{},
		Status:        StatusUnavailable,
	}
	fail := func(err error) (Report, error) {
		rep.Error = err.Error()
		rep.Status = StatusUnavailable
		return rep, err
	}
	look := opts.LookPath
	if look == nil {
		look = exec.LookPath
	}
	bin, err := look("git")
	if err != nil || strings.TrimSpace(bin) == "" {
		return fail(fmt.Errorf("git is not installed or not on PATH"))
	}
	if absBin, aerr := filepath.Abs(bin); aerr == nil {
		bin = absBin
		if withinPath(repo, bin) {
			return fail(fmt.Errorf("refusing to run git from inside the repository: %s", bin))
		}
	}
	run := opts.Runner
	if run == nil {
		run = core.ExecRunner{
			Timeout: gitTimeout,
			MaxOut:  maxGitOutput,
			Scrub:   scrubGitEnv,
			Env:     func() []string { return safeGitEnvFor(repo) },
		}
	}
	g := gitCLI{bin: bin, dir: repo, run: run}

	ref, tip, err := g.resolveBranch(ctx, opts.Branch)
	if err != nil {
		return fail(err)
	}
	rep.Branch = ref

	changes, partial, newest, err := g.readChanges(ctx, ref, tip, now)
	if err != nil {
		return fail(err)
	}
	rep.Available = true
	rep.Partial = partial
	if newest != nil {
		rep.Last = newest.UTC().Format(time.RFC3339)
	}
	rep.Now = weekOf(changes, func(ago float64) bool { return ago < WindowDays })
	rep.Before = weekOf(changes, func(ago float64) bool { return ago >= WindowDays })
	for _, c := range changes {
		idx := Days - 1 - int(math.Floor(c.ago))
		if idx >= 0 && idx < Days {
			rep.Days[idx]++
		}
	}
	rep.Sparkline = Sparkline(rep.Days)

	lim, source, lerr, explicit := loadForReport(repo, opts.LimitsPath)
	if lerr != nil {
		rep.LimitsError = lerr.Error()
		if explicit {
			rep.Alerts = regressions(rep)
			rep.Status = StatusAlert
			return rep, lerr
		}
	} else if lim != nil {
		rep.LimitsSource = source
		rep.Limits = Evaluate(rep, lim)
	}
	rep.Alerts = regressions(rep)
	rep.Status = StatusOK
	if rep.LimitsError != "" || len(rep.Alerts) > 0 {
		rep.Status = StatusAlert
	}
	for _, l := range rep.Limits {
		if l.State == StateOver {
			rep.Status = StatusAlert
			break
		}
	}
	return rep, nil
}

func loadForReport(repo, explicitPath string) (Limits, string, error, bool) {
	if strings.TrimSpace(explicitPath) != "" {
		lim, err := LoadLimits(explicitPath)
		return lim, explicitPath, err, true
	}
	defaultPath := filepath.Join(repo, DefaultLimitsFile)
	if fi, err := os.Stat(defaultPath); err == nil && fi != nil {
		lim, err := LoadLimits(defaultPath)
		return lim, defaultPath, err, false
	}
	openPath := filepath.Join(repo, ".openfactory.json")
	if _, err := os.Stat(openPath); err == nil {
		lim, has, err := loadOpenFactoryLimits(openPath)
		if err != nil {
			return nil, openPath, err, false
		}
		if has {
			return lim, openPath, nil, false
		}
	}
	return nil, "", nil, false
}

func (g gitCLI) resolveBranch(ctx context.Context, asked string) (ref, sha string, err error) {
	check := func(candidate string) (string, bool) {
		out, exit, rerr := g.runGit(ctx, "rev-parse", "--verify", "-q", "--end-of-options", candidate+"^{commit}")
		if rerr != nil || exit != 0 {
			return "", false
		}
		s := strings.TrimSpace(string(out))
		if s == "" {
			return "", false
		}
		return s, true
	}
	if asked != "" {
		if c, ok := check(asked); ok {
			return asked, c, nil
		}
		return "", "", fmt.Errorf("branch %q is not a commit", asked)
	}
	for _, c := range []string{"origin/HEAD", "origin/main", "origin/master", "main", "master", "HEAD"} {
		if s, ok := check(c); ok {
			return c, s, nil
		}
	}
	return "", "", fmt.Errorf("git has no history to read here")
}

type gitCommit struct {
	id      string
	parents []string
	ct      int64
	at      int64
	subject string
	landed  time.Time
	made    time.Time
}

type change struct {
	ago    float64 // days before now, clamped at 0
	took   *float64
	repair bool
	revert bool
	pr     bool
}

func (g gitCLI) readChanges(ctx context.Context, ref, tip string, now time.Time) ([]change, bool, *time.Time, error) {
	since := now.Add(-60 * 24 * time.Hour).UTC().Format(time.RFC3339)
	out, exit, err := g.runGit(ctx,
		"log", "--no-show-signature", "-z",
		"-n", strconv.Itoa(MaxHistory),
		"--since="+since,
		"--format=%H%x1f%P%x1f%ct%x1f%at%x1f%s",
		"--end-of-options", ref,
	)
	if err != nil {
		return nil, false, nil, fmt.Errorf("git log failed: %w", err)
	}
	if exit != 0 {
		return nil, false, nil, fmt.Errorf("git log failed (exit %d)", exit)
	}
	all := map[string]gitCommit{}
	order := make([]gitCommit, 0, 128)
	for _, rec := range bytes.Split(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		fields := strings.SplitN(string(rec), "\x1f", 5)
		if len(fields) < 5 {
			continue
		}
		ct, cerr := strconv.ParseInt(fields[2], 10, 64)
		at, aerr := strconv.ParseInt(fields[3], 10, 64)
		if cerr != nil || aerr != nil {
			continue
		}
		parents := strings.Fields(fields[1])
		c := gitCommit{
			id:      fields[0],
			parents: parents,
			ct:      ct,
			at:      at,
			subject: fields[4],
			landed:  time.Unix(ct, 0).UTC(),
			made:    time.Unix(at, 0).UTC(),
		}
		if _, dup := all[c.id]; !dup {
			all[c.id] = c
			order = append(order, c)
		}
	}
	partial := len(order) >= MaxHistory
	if sout, sexit, serr := g.runGit(ctx, "rev-parse", "--is-shallow-repository"); serr == nil && sexit == 0 {
		if strings.TrimSpace(string(sout)) == "true" {
			partial = true
		}
	}
	if len(order) == 0 {
		return nil, partial, nil, nil
	}
	startID := tip
	if _, ok := all[startID]; !ok {
		startID = order[0].id
	}
	// The main line is the first-parent chain. Commits brought in by merges are attributed to the
	// merge that landed them, oldest first, so an earlier change owns what it brought in.
	line := make([]gitCommit, 0, len(order))
	seenLine := map[string]bool{}
	for id := startID; id != "" && !seenLine[id]; {
		c, ok := all[id]
		if !ok {
			break
		}
		seenLine[id] = true
		line = append(line, c)
		if len(c.parents) == 0 {
			break
		}
		id = c.parents[0]
	}
	var newest *time.Time
	if len(line) > 0 {
		t := line[0].landed
		newest = &t
	}
	seen := map[string]bool{}
	bring := func(fromID string) float64 {
		first := math.Inf(1)
		stack := []string{fromID}
		for len(stack) > 0 {
			id := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			c, ok := all[id]
			if !ok || seen[id] {
				continue
			}
			seen[id] = true
			if len(c.parents) < 2 {
				if made := float64(c.made.UnixNano()) / 1e6; made < first {
					first = made
				}
			}
			stack = append(stack, c.parents...)
		}
		return first
	}
	nowMs := float64(now.UnixNano()) / 1e6
	changes := []change{}
	for i := len(line) - 1; i >= 0; i-- {
		c := line[i]
		seen[c.id] = true
		firsts := make([]float64, 0, max(0, len(c.parents)-1))
		if len(c.parents) > 1 {
			for _, p := range c.parents[1:] {
				firsts = append(firsts, bring(p))
			}
		}
		var took *float64
		if len(firsts) > 0 {
			minMade := math.Inf(1)
			for _, f := range firsts {
				if f < minMade {
					minMade = f
				}
			}
			if !math.IsInf(minMade, 1) {
				landedMs := float64(c.landed.UnixNano()) / 1e6
				h := (landedMs - minMade) / 3.6e6
				if h < 0 {
					h = 0
				}
				took = &h
			}
		}
		ago := (nowMs - float64(c.landed.UnixNano())/1e6) / 8.64e7
		if ago < 0 {
			ago = 0
		}
		if ago >= Days {
			continue
		}
		isRevert := isRevertSubject(c.subject)
		changes = append(changes, change{
			ago:    ago,
			took:   took,
			repair: isRepairSubject(c.subject),
			revert: isRevert,
			pr:     prRE.MatchString(c.subject),
		})
	}
	return changes, partial, newest, nil
}

func weekOf(changes []change, keep func(ago float64) bool) Week {
	w := Week{}
	var times []float64
	for _, c := range changes {
		if !keep(c.ago) {
			continue
		}
		w.Shipped++
		if c.pr {
			w.PRs++
		}
		if c.took != nil {
			w.Timed++
			times = append(times, *c.took)
		}
		if c.repair {
			w.Repairs++
		}
		if c.revert {
			w.Reverts++
		}
	}
	if w.Shipped > 0 {
		pct := float64(w.Repairs) / float64(w.Shipped) * 100
		w.RepairPct = &pct
	}
	if len(times) > 0 {
		sort.Float64s(times)
		var med float64
		n := len(times)
		if n%2 == 1 {
			med = times[n/2]
		} else {
			med = (times[(n-1)/2] + times[n/2]) / 2
		}
		w.Hours = &med
	}
	return w
}

func withinPath(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
