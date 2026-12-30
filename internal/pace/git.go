package pace

import (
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

// gitCommit is one record of git log. Parents are indexes into the commit slice (-1 when git did not
// return that parent), kept as a range of the shared parents arena so a record costs no allocation.
type gitCommit struct {
	id        string
	parentOff int32
	parentLen int32
	at        int64
	ct        int64
	subject   string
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
	commits, parents := parseGitLog(out)
	partial := len(commits) >= MaxHistory
	if sout, sexit, serr := g.runGit(ctx, "rev-parse", "--is-shallow-repository"); serr == nil && sexit == 0 {
		if strings.TrimSpace(string(sout)) == "true" {
			partial = true
		}
	}
	if len(commits) == 0 {
		return nil, partial, nil, nil
	}
	parentsOf := func(i int32) []int32 {
		c := &commits[i]
		return parents[c.parentOff : c.parentOff+c.parentLen]
	}
	startIdx := int32(-1)
	for i := range commits {
		if commits[i].id == tip {
			startIdx = int32(i)
			break
		}
	}
	if startIdx < 0 {
		startIdx = 0
	}
	// The main line is the first-parent chain. Commits brought in by merges are attributed to the
	// merge that landed them, oldest first, so an earlier change owns what it brought in.
	line := make([]int32, 0, len(commits))
	seen := make([]bool, len(commits))
	for id := startIdx; id >= 0 && !seen[id]; {
		seen[id] = true
		line = append(line, id)
		ps := parentsOf(id)
		if len(ps) == 0 {
			break
		}
		id = ps[0]
	}
	// seen doubled as the main-line marker above; the walk below needs it empty again, and marks the
	// line oldest-first as it goes, exactly as the map-based version did.
	clear(seen)
	var newest *time.Time
	if len(line) > 0 {
		t := time.Unix(commits[line[0]].ct, 0).UTC()
		newest = &t
	}
	var stack []int32
	bring := func(from int32) float64 {
		first := math.Inf(1)
		stack = append(stack[:0], from)
		for len(stack) > 0 {
			id := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if id < 0 || seen[id] {
				continue
			}
			seen[id] = true
			ps := parentsOf(id)
			if len(ps) < 2 {
				if made := float64(time.Unix(commits[id].at, 0).UnixNano()) / 1e6; made < first {
					first = made
				}
			}
			stack = append(stack, ps...)
		}
		return first
	}
	nowMs := float64(now.UnixNano()) / 1e6
	changes := make([]change, 0, len(line))
	for i := len(line) - 1; i >= 0; i-- {
		idx := line[i]
		c := &commits[idx]
		seen[idx] = true
		var took *float64
		if ps := parentsOf(idx); len(ps) > 1 {
			minMade := math.Inf(1)
			for _, p := range ps[1:] {
				if f := bring(p); f < minMade {
					minMade = f
				}
			}
			if !math.IsInf(minMade, 1) {
				landedMs := float64(time.Unix(c.ct, 0).UnixNano()) / 1e6
				h := (landedMs - minMade) / 3.6e6
				if h < 0 {
					h = 0
				}
				took = &h
			}
		}
		ago := (nowMs - float64(time.Unix(c.ct, 0).UnixNano())/1e6) / 8.64e7
		if ago < 0 {
			ago = 0
		}
		if ago >= Days {
			continue
		}
		repair, revert := classifySubject(c.subject)
		changes = append(changes, change{
			ago:    ago,
			took:   took,
			repair: repair,
			revert: revert,
			pr:     isPRSubject(c.subject),
		})
	}
	return changes, partial, newest, nil
}

// parseGitLog reads the -z records of readChanges' git log without copying them: ids and subjects
// are substrings of one string. Malformed records are skipped and a repeated id keeps its first
// record. The returned parent indexes point into the commit slice, -1 for a commit git omitted.
func parseGitLog(out []byte) ([]gitCommit, []int32) {
	text := string(out)
	commits := make([]gitCommit, 0, strings.Count(text, "\x00")+1)
	index := make(map[string]int32, cap(commits))
	var rawParents []string
	type span struct{ off, n int32 }
	var spans []span
	for len(text) > 0 {
		var rec string
		if i := strings.IndexByte(text, 0); i >= 0 {
			rec, text = text[:i], text[i+1:]
		} else {
			rec, text = text, ""
		}
		if rec == "" {
			continue
		}
		id, rest, ok := strings.Cut(rec, "\x1f")
		if !ok {
			continue
		}
		par, rest, ok := strings.Cut(rest, "\x1f")
		if !ok {
			continue
		}
		cts, rest, ok := strings.Cut(rest, "\x1f")
		if !ok {
			continue
		}
		ats, subject, ok := strings.Cut(rest, "\x1f")
		if !ok {
			continue
		}
		ct, cerr := strconv.ParseInt(cts, 10, 64)
		at, aerr := strconv.ParseInt(ats, 10, 64)
		if cerr != nil || aerr != nil {
			continue
		}
		if _, dup := index[id]; dup {
			continue
		}
		index[id] = int32(len(commits))
		off := int32(len(rawParents))
		for par != "" { // ids are hex, so splitting on single spaces is what strings.Fields did
			var p string
			if j := strings.IndexByte(par, ' '); j >= 0 {
				p, par = par[:j], par[j+1:]
			} else {
				p, par = par, ""
			}
			if p != "" {
				rawParents = append(rawParents, p)
			}
		}
		spans = append(spans, span{off, int32(len(rawParents)) - off})
		commits = append(commits, gitCommit{id: id, ct: ct, at: at, subject: subject})
	}
	parents := make([]int32, len(rawParents))
	for i, p := range rawParents {
		if j, ok := index[p]; ok {
			parents[i] = j
		} else {
			parents[i] = -1
		}
	}
	for i := range commits {
		commits[i].parentOff, commits[i].parentLen = spans[i].off, spans[i].n
	}
	return commits, parents
}

// isPRSubject is prRE.MatchString behind a check that skips the regexp for the vast majority of
// subjects: both of its alternatives need a '#'.
func isPRSubject(subject string) bool {
	return strings.IndexByte(subject, '#') >= 0 && prRE.MatchString(subject)
}

// classifySubject reports isRepairSubject and isRevertSubject from one Gitmoji strip.
func classifySubject(subject string) (repair, revert bool) {
	tokens, rest := stripLeadingGitmoji(subject)
	for _, tok := range tokens {
		switch tok {
		case "⏪", ":rewind:":
			return true, true
		}
	}
	for _, tok := range tokens {
		switch tok {
		case "🐛", "🩹", "🚑", ":bug:", ":adhesive_bandage:", ":ambulance:":
			return true, revertRE.MatchString(rest)
		}
	}
	if len(rest) == 0 {
		return false, false
	}
	// Every repairRE and revertRE alternative starts with one of these (case-insensitively; none of
	// the letters has a non-ASCII fold), so any other subject skips the regexps entirely.
	switch rest[0] {
	case 'm', 'M', 'b', 'B', 'h', 'H', 'f', 'F', 'r', 'R', '\'', '"':
	default:
		return false, false
	}
	if revertRE.MatchString(rest) {
		return true, true
	}
	return repairRE.MatchString(rest), false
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
