package cli_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/cli"
	"github.com/andrew-bierman/abacus/internal/core"
)

// hintRig is a release server that counts requests, with the state and config folders in a temp dir.
type hintRig struct {
	t    *testing.T
	hits *atomic.Int32
	d    cli.Deps
}

func newHintRig(t *testing.T, latest, current, exe string) *hintRig {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("CI", "")
	hits := &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, "/andrew-bierman/abacus/releases/tag/v"+latest, http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	d := cli.Deps{Out: &bytes.Buffer{}, Version: current, Update: cli.UpdateSource{DownloadURL: srv.URL},
		Exe: func() (string, error) { return exe, nil }}
	return &hintRig{t: t, hits: hits, d: d}
}

func (r *hintRig) hint() string { return cli.UpdateHint(context.Background(), r.d) }

func TestUpdateHintSaysHowToUpdateForEachInstall(t *testing.T) {
	for exe, want := range map[string]string{
		"/usr/local/bin/abacus":                            "Run: abacus update",
		"/opt/homebrew/bin/abacus":                         "brew upgrade abacus",
		"/Applications/Abacus.app/Contents/Helpers/abacus": "Check for Updates",
	} {
		r := newHintRig(t, "0.18.0", "0.17.0", exe)
		if got := r.hint(); !strings.HasPrefix(got, "Update available: v0.18.0.") || !strings.Contains(got, want) {
			t.Errorf("%s: %q", exe, got)
		}
	}
}

func TestUpdateHintIsQuietWhenCurrentOrNewer(t *testing.T) {
	for _, cur := range []string{"0.18.0", "0.19.0", "dev", "0.18.0-rc.1"} {
		if got := newHintRig(t, "0.18.0", cur, "/usr/local/bin/abacus").hint(); got != "" {
			t.Errorf("current %s: %q", cur, got)
		}
	}
}

func TestUpdateHintOffSwitches(t *testing.T) {
	cases := map[string]func(r *hintRig){
		"ABACUS_UPDATE_CHECK=0":   func(r *hintRig) { t.Setenv("ABACUS_UPDATE_CHECK", "0") },
		"ABACUS_UPDATE_CHECK=off": func(r *hintRig) { t.Setenv("ABACUS_UPDATE_CHECK", "off") },
		"CI":                      func(r *hintRig) { t.Setenv("CI", "true") },
		"no terminal": func(r *hintRig) {
			f, err := os.CreateTemp(t.TempDir(), "out") // a file is not a terminal
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { f.Close() })
			r.d.Out = f
		},
		"update_check off": func(r *hintRig) {
			r.d.Config = core.ConfigStore{Path: filepath.Join(t.TempDir(), "config.json")}
			if err := r.d.Config.Update(func(c *core.Config) error { return c.Set("update_check", "off") }); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, off := range cases {
		r := newHintRig(t, "0.18.0", "0.17.0", "/usr/local/bin/abacus")
		off(r)
		if got := r.hint(); got != "" || r.hits.Load() != 0 {
			t.Errorf("%s: hint %q after %d requests; it must not even look", name, got, r.hits.Load())
		}
	}
}

func TestUpdateHintAsksGitHubOnceADayAndFailsSilently(t *testing.T) {
	r := newHintRig(t, "0.18.0", "0.17.0", "/usr/local/bin/abacus")
	if r.hint() == "" || r.hint() == "" || r.hits.Load() != 1 {
		t.Errorf("second read must come from the cache: %d requests", r.hits.Load())
	}
	p, err := core.DefaultUpdateCheckPath()
	if err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("cache file: %v %v", st, err)
	}
	// a day later it asks again
	r.d.Now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	r.hint()
	if r.hits.Load() != 2 {
		t.Errorf("after a day: %d requests", r.hits.Load())
	}
	// unreachable: no hint, no panic, nothing cached
	down := newHintRig(t, "0.18.0", "0.17.0", "/usr/local/bin/abacus")
	down.d.Update = cli.UpdateSource{DownloadURL: "http://127.0.0.1:1"}
	if got := down.hint(); got != "" {
		t.Errorf("unreachable: %q", got)
	}
}

// The cache is replaced, never rewritten in place: every abacus start reads it, so a start that overlaps another's
// write must see the old answer or the new one, not an empty or half-written file (which reads as "no answer yet"
// and costs a network request).
func TestUpdateHintCacheIsReplacedNotRewrittenInPlace(t *testing.T) {
	r := newHintRig(t, "0.18.0", "0.17.0", "/usr/local/bin/abacus")
	p, err := core.DefaultUpdateCheckPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	old := `{"checked_at":"2000-01-01T00:00:00Z","tag":"v0.0.1"}`
	if err := os.WriteFile(p, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	held := p + ".held" // a second name for the old file: an in-place write would change what it holds
	if err := os.Link(p, held); err != nil {
		t.Skipf("no hard links here: %v", err)
	}
	if r.hint() == "" {
		t.Fatal("no hint from the release server")
	}
	if b, err := os.ReadFile(held); err != nil || string(b) != old {
		t.Errorf("the old cache file was rewritten in place: %q %v", b, err)
	}
	if b, err := os.ReadFile(p); err != nil || !strings.Contains(string(b), "v0.18.0") {
		t.Errorf("the new cache is not in place: %q %v", b, err)
	}
	if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("cache file mode: %v %v", st, err)
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(p), ".schema-*.tmp"))
	if len(left) != 0 {
		t.Errorf("temp files left behind: %v", left)
	}
}
