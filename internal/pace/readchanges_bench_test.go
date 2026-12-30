package pace

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"
)

type logRunner struct{ log []byte }

func (r logRunner) Run(_ context.Context, _ string, args ...string) ([]byte, int, error) {
	for _, a := range args {
		if a == "log" {
			return r.log, 0, nil
		}
	}
	return []byte("false\n"), 0, nil
}

var benchSubjects = []string{
	"✨ feat(core): add a thing",
	"🐛 fix(cli): stop crashing",
	":bug: fix(tui): paint",
	"⚡ perf(graph): faster (#123)",
	"Merge pull request #45 from foo/bar",
	"fix: typo",
	"Revert \"feat: x\"",
	"docs: update readme (#9)",
	"🔧 chore: bump deps",
	"refactor(rex): split parser",
	"👨‍👩‍👧 family emoji subject without gitmoji",
	"hotfix the thing",
}

// synthLog builds n commits, one per ~minute, in git log's newest-first order. Every 7th commit is a
// two-parent merge of a short side branch.
func synthLog(n int, now time.Time) []byte {
	var b bytes.Buffer
	ids := make([]string, n+1)
	for i := range ids {
		ids[i] = fmt.Sprintf("%040x", i+1)
	}
	for i := n - 1; i >= 0; i-- {
		ct := now.Add(-time.Duration(n-i) * time.Minute).Unix()
		parents := ids[i]
		if i%7 == 0 && i > 3 {
			parents += " " + ids[i-2]
		}
		if i == 0 {
			parents = ""
		}
		fmt.Fprintf(&b, "%s\x1f%s\x1f%d\x1f%d\x1f%s\x00", ids[i+1], parents, ct, ct-90, benchSubjects[i%len(benchSubjects)])
	}
	return b.Bytes()
}

func BenchmarkReadChanges(b *testing.B) {
	now := time.Unix(1_800_000_000, 0).UTC()
	for _, n := range []int{2000, 40000} {
		log := synthLog(n, now)
		g := gitCLI{bin: "git", dir: ".", run: logRunner{log}}
		tip := fmt.Sprintf("%040x", n)
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, _, _, err := g.readChanges(context.Background(), "main", tip, now); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkSubjectClass(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		for _, s := range benchSubjects {
			isRepairSubject(s)
			isRevertSubject(s)
			prRE.MatchString(s)
		}
	}
}
