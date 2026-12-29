package rex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/andrew-bierman/abacus/internal/core"
)

// addRexSeeds adds the shapes every rex output parser must refuse or read as empty, the given bodies, and the
// recorded rex output in testdata (names ending in .json).
func addRexSeeds(f *testing.F, seeds ...string) {
	f.Helper()
	for _, s := range []string{"", " ", "null", "{}", "[]", "{", `"x"`, "7", "[[[[[[[["} {
		f.Add([]byte(s))
	}
	for _, s := range seeds {
		if !strings.HasSuffix(s, ".json") {
			f.Add([]byte(s))
			continue
		}
		b, err := os.ReadFile(filepath.Join("testdata", s))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
}

// noEscape fails when text that ends up on a terminal still holds an escape character.
func noEscape(t *testing.T, texts ...string) {
	t.Helper()
	for _, s := range texts {
		if strings.ContainsRune(s, '\x1b') {
			t.Errorf("a terminal escape survived in %q", s)
		}
	}
}

func FuzzParseTriage(f *testing.F) {
	addRexSeeds(f, "triage-action.json", "triage-pigeon.json",
		`{"panes":null}`, `{"panes":[null]}`, `{"panes":[{}]}`, `{"panes":{}}`,
		`{"observed_at":"NaN","panes":[]}`, `{"observed_at":-1e400,"panes":[]}`, `{"observed_at":1798503300000,"panes":[]}`,
		`{"panes":[{"session_id":"s","block_id":"b","harness":"/usr/bin/Claude --x","bucket":"Needs-You","title":"\u001b[31mred","updated_at":"2026-12-29T00:15:00Z"}]}`,
		`{"panes":[{"session_id":"s","block_id":"b","cwd":"/none/repo.worktrees/feat-x","pid":-4}]}`,
		`{"panes":[{"session_id":"s","block_id":"b","repo":"repo.worktrees/feat-x"},{"session_id":"s","block_id":"b2","repo_slug":"git@host:owner/repo"}]}`,
		`{"panes":[{"session_id":"s","block_id":"b","choice":{"question":"?","options":[{"n":1,"label":"a"}],"more":[""]},"background_tasks":["",""]}]}`,
		`{"panes":[],"away_note":{"elapsed_s":-1,"finished_count":2,"needs_you_count":1},"delta":{"elapsed_s":-1,"finished":[{}],"needs_you":null},"health":{"starved_repos":["a",""]}}`)
	f.Fuzz(func(t *testing.T, data []byte) {
		snap, ok := ParseTriage(data)
		if !ok {
			return
		}
		check := func(when string) {
			b := snap.Buckets()
			total := len(b.NeedsYou) + len(b.Working) + len(b.Quiet)
			if total != len(snap.Panes) || total > triageMaxPanes ||
				snap.Counts != (TriageCounts{NeedsYou: len(b.NeedsYou), Working: len(b.Working), Quiet: len(b.Quiet), Total: total}) {
				t.Errorf("%s: counts %+v do not match %d panes", when, snap.Counts, len(snap.Panes))
			}
			if snap.ObservedAt < 0 {
				t.Errorf("%s: observed_at = %d", when, snap.ObservedAt)
			}
			for _, p := range snap.Panes {
				if p.SessionID == "" || p.BlockID == "" || p.Harness == "" {
					t.Errorf("%s: a pane without an id or harness: %+v", when, p)
				}
				noEscape(t, p.SessionID, p.BlockID, p.Harness, p.Title, p.Ask, p.Repo, p.Branch)
			}
		}
		check("parsed")
		before := len(snap.Panes)
		snap.Normalize()
		check("normalized again")
		if len(snap.Panes) != before {
			t.Errorf("a second Normalize kept %d of %d panes", len(snap.Panes), before)
		}
	})
}

func FuzzParseLS(f *testing.F) {
	addRexSeeds(f, "ls-14.json", "ls-fleet.json", "ls-help-example.json", "ls-null.json",
		`{"sessions":{}}`, `{"sessions":[1]}`, `{"sessions":[null]}`, `{"sessions":[{"label":"x"}]}`, `{"sessions":[{"session_id":"a","label":7}]}`,
		`{"sessions":[{"session_id":"a\u001b[2J","label":"\u001b[31mred"}]}`)
	f.Fuzz(func(t *testing.T, data []byte) {
		ss, truncated, err := parseLS(data)
		if err != nil {
			if ss != nil || truncated {
				t.Errorf("an unrecognized list still gave %d sessions (truncated %v)", len(ss), truncated)
			}
			return
		}
		if len(ss) > maxSessions || truncated && len(ss) != maxSessions {
			t.Errorf("%d sessions, truncated %v", len(ss), truncated)
		}
		for _, s := range ss {
			noEscape(t, s.ID, s.Label, s.text)
			if utf8.RuneCountInString(s.ID) > core.MaxIDRunes || utf8.RuneCountInString(s.Label) > core.MaxLabelRunes {
				t.Errorf("a session is not bounded: %+v", s)
			}
		}
	})
}

func FuzzParseBlocks(f *testing.F) {
	addRexSeeds(f, "block-ls.json",
		`{"blocks":null}`, `{"blocks":{}}`, `{"blocks":[null]}`, `{"blocks":[{"block_id":"--help","label":"x"}]}`,
		`{"blocks":[{"block_id":"block:01a20c1b","label":"\u001b[31mred"}]}`)
	f.Fuzz(func(t *testing.T, data []byte) {
		bs, ok := parseBlocks(data)
		if !ok && bs != nil || len(bs) > maxBlocks {
			t.Errorf("ok %v with %d panes", ok, len(bs))
		}
		for _, b := range bs {
			if !blockRE.MatchString(b.ID) { // the id ends up in a command
				t.Errorf("pane id %q is not a pane id", b.ID)
			}
			noEscape(t, b.text)
		}
	})
}

func FuzzParseWindows(f *testing.F) {
	addRexSeeds(f, "window-ls.json",
		`{"windows":null}`, `{"windows":{}}`, `{"windows":[null]}`, `{"windows":[{"label":"T-42","focused_block_id":"-S evil"}]}`,
		`{"windows":[{"label":"\u001b[31mred","focused_block_id":"block:01a20c1b"}]}`)
	f.Fuzz(func(t *testing.T, data []byte) {
		ws, ok := parseWindows(data)
		if !ok && ws != nil || len(ws) > maxBlocks {
			t.Errorf("ok %v with %d windows", ok, len(ws))
		}
		for _, w := range ws {
			if w.Focused != "" && !blockRE.MatchString(w.Focused) { // the id ends up in a command
				t.Errorf("focused pane %q is not a pane id", w.Focused)
			}
			noEscape(t, w.text)
		}
	})
}

func FuzzParseHostLabels(f *testing.F) {
	addRexSeeds(f, "hosts-list.json",
		`{"hosts":null}`, `{"hosts":{}}`, `{"hosts":[null]}`, `{"hosts":[{"host":null}]}`, `{"hosts":[{"host":{"label":7}}]}`,
		`{"hosts":[{"host":{"label":"-oProxyCommand=x"}},{"host":{"label":"mbp"}},{"host":{"label":"MBP"}},{"host":{"label":"a b"}}]}`)
	f.Fuzz(func(t *testing.T, data []byte) {
		labels, ok := parseHostLabels(data)
		if !ok && labels != nil || len(labels) > maxConfiguredHosts {
			t.Errorf("ok %v with %d hosts", ok, len(labels))
		}
		seen := map[string]bool{}
		for _, l := range labels {
			if !ValidHost(l) || seen[strings.ToLower(l)] {
				t.Errorf("host %q is not valid or is repeated in %q", l, labels)
			}
			seen[strings.ToLower(l)] = true
		}
	})
}

func FuzzParseVersion(f *testing.F) {
	addRexSeeds(f, "version-13.json", "version-14.json", "version-25.json", "version-31.json", "version-no-revision.json",
		`{"api_revision":null}`, `{"api_revision":"14"}`, `{"api_revision":-1}`, `{"api_revision":1.5}`, `{"api_revision":99999999999}`,
		`{"api_revision":14,"api_min_revision":"x"}`, `{"api_revision":14,"version":"\u001b[31m1.0"}`)
	f.Fuzz(func(t *testing.T, data []byte) {
		v, problem := parseVersion(data)
		if v.rev < 0 || v.min < 0 {
			t.Errorf("negative revision: %+v", v)
		}
		if utf8.RuneCountInString(v.ver) > 64 {
			t.Errorf("version text is not bounded: %q", v.ver)
		}
		noEscape(t, v.ver, problem)
	})
}
