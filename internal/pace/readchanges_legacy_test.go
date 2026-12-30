package pace

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Reference implementation kept for equivalence tests.
func (g gitCLI) readChangesLegacy(ctx context.Context, ref, tip string, now time.Time) ([]change, bool, *time.Time, error) {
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
	all := map[string]legacyCommit{}
	order := make([]legacyCommit, 0, 128)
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
		c := legacyCommit{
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
	line := make([]legacyCommit, 0, len(order))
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

type legacyCommit struct {
	id      string
	parents []string
	ct      int64
	at      int64
	subject string
	landed  time.Time
	made    time.Time
}

func TestReadChangesMatchesLegacy(t *testing.T) {
	now := time.Unix(1_800_000_000, 0).UTC()
	ctx := context.Background()
	hash := func(i int) string { return fmt.Sprintf("%040x", i) }
	synth := string(synthLog(500, now))
	extra := []string{
		// duplicate id (first wins), malformed records, missing parent, octopus merge, future commit
		hash(500) + "\x1f" + hash(499) + "\x1f1\x1f1\x1fdup",
		"garbage",
		hash(900) + "\x1f" + hash(901) + "\x1fNaN\x1f1\x1fbad time",
		hash(901) + "\x1f" + hash(499) + " " + hash(300) + " " + hash(200) + " " + hash(77777) + fmt.Sprintf("\x1f%d\x1f%d\x1fMerge pull request #1 from a/b", now.Unix()+3600, now.Unix()-3600),
		hash(902) + "\x1f\x1f" + fmt.Sprint(now.Add(-90*24*time.Hour).Unix()) + "\x1f5\x1f:bug: ancient",
		hash(903) + "\x1f" + hash(902) + "\x1f" + fmt.Sprint(now.Unix()-10) + "\x1f" + fmt.Sprint(now.Unix()-5000) + "\x1f🐛 Revert x",
		hash(904) + "\x1f" + hash(903) + "\x1f" + fmt.Sprint(now.Unix()-10) + "\x1f" + fmt.Sprint(now.Unix()-5000) + "\x1f⏪ undo",
		hash(905) + "\x1f" + hash(904) + "\x1f" + fmt.Sprint(now.Unix()-10) + "\x1f" + fmt.Sprint(now.Unix()-5000) + "\x1f🚑",
	}
	logs := map[string][]byte{
		"synth":      []byte(synth),
		"synth+edge": []byte(strings.Join(append(extra, synth), "\x00") + "\x00"),
		"empty":      nil,
	}
	for name, log := range logs {
		for _, tip := range []string{hash(500), hash(905), hash(901), "missing"} {
			g := gitCLI{bin: "git", dir: ".", run: logRunner{log}}
			wantC, wantP, wantN, wantErr := g.readChangesLegacy(ctx, "main", tip, now)
			gotC, gotP, gotN, gotErr := g.readChanges(ctx, "main", tip, now)
			if (wantErr == nil) != (gotErr == nil) || wantP != gotP || !reflect.DeepEqual(wantN, gotN) || !reflect.DeepEqual(wantC, gotC) {
				t.Fatalf("%s tip=%s: legacy and new readChanges differ\nlegacy: %v %v %v\nnew:    %v %v %v", name, tip[:8], len(wantC), wantP, wantN, len(gotC), gotP, gotN)
			}
		}
	}
}

func TestClassifySubjectMatchesLegacy(t *testing.T) {
	subjects := append([]string{"", " ", "🐛", "⏪", ":rewind: x", ":bug: Revert x", "🐛 revert y", "'fix x", "\"Revert z\"", "Merge branch 'hotfix/x'", "Bugfix: y", "feature", "ꓘfix", "Fixes #1", "Hotfix", "merge pull request #4 from a/fix-b", "Merge pull request #4 from a/feat",
		"pull request #12 from a/fix-b", "Pull request #3 from x/hotfix", "PULL REQUEST #3 from x/bugfix/y"}, benchSubjects...)
	for _, s := range subjects {
		repair, revert := classifySubject(s)
		if repair != isRepairSubject(s) || revert != isRevertSubject(s) {
			t.Errorf("classifySubject(%q) = %v,%v; want %v,%v", s, repair, revert, isRepairSubject(s), isRevertSubject(s))
		}
		if isPRSubject(s) != prRE.MatchString(s) {
			t.Errorf("isPRSubject(%q) differs", s)
		}
	}
}
