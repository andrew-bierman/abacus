package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func script(t *testing.T, name string, args ...string) (string, error) {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	out, err := exec.Command("bash", append([]string{"../../scripts/" + name}, args...)...).CombinedOutput()
	return string(out), err
}

func TestReleaseNotesHTMLIsTheChangelogSection(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("awk"); err != nil {
		t.Skip("awk is not installed")
	}
	cl := filepath.Join(t.TempDir(), "CHANGELOG.md")
	must(t, os.WriteFile(cl, []byte("# Changelog\n\n## [Unreleased]\n\n- not yet\n\n## [1.2.3] - 2026-01-01\n\n### Added\n\n- The `x <y>` button & **more**: see [docs](https://example.com/d).\n  A second line.\n- Another.\n\n### Fixed\n\n- Bug.\n\n## [1.2.2] - 2025-12-01\n\n- old\n"), 0o644))
	out, err := script(t, "release-notes-html.sh", "1.2.3", cl)
	must(t, err)
	for _, want := range []string{"<h3>Added</h3>", "<h3>Fixed</h3>", "<code>x &lt;y&gt;</code> button &amp; <strong>more</strong>",
		`<a href="https://example.com/d">docs</a>`, "A second line.</li>", "<li>Another.</li>"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	for _, not := range []string{"not yet", "old", "2026-01-01"} {
		if strings.Contains(out, not) {
			t.Errorf("%q leaked into the notes", not)
		}
	}
	out, err = script(t, "release-notes-html.sh", "9.9.9", cl)
	must(t, err)
	if strings.TrimSpace(out) != "<p>Abacus 9.9.9</p>" {
		t.Errorf("a version without a section should get one plain line, got %q", out)
	}
}

func TestVerifyAppcast(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("xmllint"); err != nil {
		t.Skip("xmllint is not installed")
	}
	good := "testdata/appcast-0.18.0.xml" // made by scripts/make-appcast.sh on a real image, version rewritten
	abs, err := filepath.Abs(good)
	must(t, err)
	if out, err := script(t, "verify-appcast.sh", abs, "0.18.0", "--newer-than", "0.17.0"); err != nil {
		t.Fatalf("a good appcast failed: %v\n%s", err, out)
	}
	b, err := os.ReadFile(good)
	must(t, err)
	bad := map[string]struct {
		edit    func(string) string
		version string
		args    []string
		want    string
	}{
		"unsigned":   {func(s string) string { return regexpDrop(s, ` sparkle:edSignature="[^"]*"`) }, "0.18.0", nil, "edSignature"},
		"other file": {func(s string) string { return strings.Replace(s, "Abacus-0.18.0-universal.dmg", "Other.dmg", 1) }, "0.18.0", nil, "enclosure url"},
		"http":       {func(s string) string { return strings.Replace(s, "https://github.com", "http://github.com", 1) }, "0.18.0", nil, "enclosure url"},
		"wrong build": {func(s string) string {
			return strings.Replace(s, "<sparkle:version>0.18.0", "<sparkle:version>0.17.0", 1)
		}, "0.18.0", nil, "sparkle:version"},
		"no notes":     {func(s string) string { return regexpDrop(s, `(?s)<description>.*</description>`) }, "0.18.0", nil, "release notes"},
		"two items":    {func(s string) string { return strings.Replace(s, "</channel>", "<item></item></channel>", 1) }, "0.18.0", nil, "exactly one item"},
		"not newer":    {func(s string) string { return s }, "0.18.0", []string{"--newer-than", "0.18.0"}, "not newer"},
		"older (semv)": {func(s string) string { return s }, "0.18.0", []string{"--newer-than", "0.100.0"}, "not newer"},
	}
	for name, c := range bad {
		f := filepath.Join(t.TempDir(), "appcast.xml")
		must(t, os.WriteFile(f, []byte(c.edit(string(b))), 0o644))
		out, err := script(t, "verify-appcast.sh", append([]string{f, c.version}, c.args...)...)
		if err == nil || !strings.Contains(out, c.want) {
			t.Errorf("%s: want failure mentioning %q, got err=%v out=%q", name, c.want, err, out)
		}
	}
	// 0.9.0 -> 0.10.0 is an upgrade, not a downgrade: the comparison is numeric per component.
	f := filepath.Join(t.TempDir(), "appcast.xml")
	must(t, os.WriteFile(f, []byte(strings.ReplaceAll(string(b), "0.18.0", "0.10.0")), 0o644))
	if out, err := script(t, "verify-appcast.sh", f, "0.10.0", "--newer-than", "0.9.0"); err != nil {
		t.Errorf("0.10.0 must be newer than 0.9.0: %v\n%s", err, out)
	}
}

// The appcast with deltas (testdata/appcast-0.18.0-deltas.xml: Sparkle's own output shape, from 0.17.0 and 0.16.0).
func TestVerifyAppcastDeltas(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("xmllint"); err != nil {
		t.Skip("xmllint is not installed")
	}
	abs, err := filepath.Abs("testdata/appcast-0.18.0-deltas.xml")
	must(t, err)
	b, err := os.ReadFile(abs)
	must(t, err)
	dir := t.TempDir()
	sized := func(d, name string, n int64) {
		f, err := os.Create(filepath.Join(d, name))
		must(t, err)
		must(t, f.Truncate(n))
		must(t, f.Close())
	}
	assets := filepath.Join(dir, "assets")
	must(t, os.Mkdir(assets, 0o755))
	sized(assets, "Abacus-0.18.0-universal.dmg", 4745278)
	sized(assets, "Abacus0.18.0-0.17.0.delta", 464862)
	sized(assets, "Abacus0.18.0-0.16.0.delta", 12619254)
	rel := filepath.Join(dir, "releases.txt")
	must(t, os.WriteFile(rel, []byte("v0.16.0\nv0.17.0\nv0.18.0\n"), 0o644))
	out, err := script(t, "verify-appcast.sh", abs, "0.18.0", "--newer-than", "0.17.0", "--assets", assets, "--releases", rel)
	if err != nil || !strings.Contains(out, "2 deltas (from 0.17.0 0.16.0)") || strings.Contains(out, "warning") {
		t.Fatalf("a good appcast with deltas failed or warned: %v\n%s", err, out)
	}
	// A feed without deltas is valid but says so: every update is then a full download.
	plain, err := filepath.Abs("testdata/appcast-0.18.0.xml")
	must(t, err)
	if out, err := script(t, "verify-appcast.sh", plain, "0.18.0"); err != nil || !strings.Contains(out, "no delta updates") {
		t.Errorf("no deltas must pass with a warning: %v\n%s", err, out)
	}

	d1 := "https://github.com/andrew-bierman/abacus/releases/download/v0.18.0/Abacus0.18.0-0.17.0.delta"
	bad := map[string]struct {
		edit func(string) string
		args []string
		want string
	}{
		"delta unsigned": {func(s string) string {
			return strings.Replace(s, ` sparkle:edSignature="1+bq8GOdrfMmHu0Jc5gsJhWxYspBQp9jFepobqPH/olGR73u6GVk90U3EeX+JCta3ZykSacLXYYOEn0QqujWDQ=="`, "", 1)
		}, nil, "has no sparkle:edSignature"},
		"delta from newer":  {func(s string) string { return strings.Replace(s, `deltaFrom="0.17.0"`, `deltaFrom="0.19.0"`, 1) }, nil, "not from an older version"},
		"delta from itself": {func(s string) string { return strings.Replace(s, `deltaFrom="0.17.0"`, `deltaFrom="0.18.0"`, 1) }, nil, "not from an older version"},
		"delta from twice":  {func(s string) string { return strings.Replace(s, `deltaFrom="0.16.0"`, `deltaFrom="0.17.0"`, 1) }, nil, "two deltas from 0.17.0"},
		"delta no from":     {func(s string) string { return strings.Replace(s, `sparkle:deltaFrom="0.17.0" `, "", 1) }, nil, "no sparkle:deltaFrom"},
		"delta http":        {func(s string) string { return strings.Replace(s, d1, strings.Replace(d1, "https", "http", 1), 1) }, nil, "not a .delta file"},
		"delta other release": {func(s string) string {
			return strings.Replace(s, "/v0.18.0/Abacus0.18.0-0.17.0.delta", "/v0.17.0/Abacus0.18.0-0.17.0.delta", 1)
		}, nil, "not a .delta file"},
		"delta not delta": {func(s string) string {
			return strings.Replace(s, "Abacus0.18.0-0.17.0.delta", "Abacus0.18.0-0.17.0.zip", 1)
		}, nil, "not a .delta file"},
		"delta bad length":    {func(s string) string { return strings.Replace(s, `length="464862"`, `length="0"`, 1) }, nil, "bad length"},
		"length differs":      {func(s string) string { return strings.Replace(s, `length="464862"`, `length="464863"`, 1) }, []string{"--assets", assets}, "is not the file size"},
		"full length differs": {func(s string) string { return strings.Replace(s, `length="4745278"`, `length="4745279"`, 1) }, []string{"--assets", assets}, "is not the file size"},
		"unknown release":     {func(s string) string { return s }, []string{"--releases", filepath.Join(dir, "none.txt")}, "no such release"},
	}
	must(t, os.WriteFile(filepath.Join(dir, "none.txt"), []byte("v0.17.0\n"), 0o644))
	for name, c := range bad {
		f := filepath.Join(t.TempDir(), "appcast.xml")
		must(t, os.WriteFile(f, []byte(c.edit(string(b))), 0o644))
		out, err := script(t, "verify-appcast.sh", append([]string{f, "0.18.0"}, c.args...)...)
		if err == nil || !strings.Contains(out, c.want) {
			t.Errorf("%s: want failure mentioning %q, got err=%v out=%q", name, c.want, err, out)
		}
	}
	// A listed delta that is not among the files to publish.
	must(t, os.Remove(filepath.Join(assets, "Abacus0.18.0-0.16.0.delta")))
	if out, err := script(t, "verify-appcast.sh", abs, "0.18.0", "--assets", assets); err == nil || !strings.Contains(out, "is not in") {
		t.Errorf("a listed delta without its file must fail: err=%v out=%q", err, out)
	}
}

// make-appcast.sh with stand-ins for generate_appcast, hdiutil and plutil: which earlier images are offered for deltas, what
// happens when one cannot be read and when generate_appcast fails.
func TestMakeAppcastDeltaSelectionAndFallback(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("xmllint"); err != nil {
		t.Skip("xmllint is not installed")
	}
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	must(t, os.Mkdir(bin, 0o755))
	stub := func(name, body string) {
		must(t, os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o755))
	}
	// An "image" is a file holding the app version its stand-in mount shows.
	stub("hdiutil", `[ "$1" = attach ] || exit 0
for a; do f="$a"; done
while [ "$1" != -mountpoint ]; do shift; done
mkdir -p "$2/Abacus.app/Contents" && cp "$f" "$2/Abacus.app/Contents/Info.plist"
`)
	stub("plutil", `for a; do f="$a"; done; cat "$f"
`)
	// Logs the files it was given; fails when given earlier images and GEN_FAIL is set; writes the feed in GEN_FEED and,
	// for a feed with deltas, the delta files it lists.
	stub("generate_appcast", `for a; do dir="$a"; done
while [ "$#" -gt 1 ]; do [ "$1" = -o ] && out="$2"; shift; done
ls "$dir" | grep -v '\.html$' | tr '\n' ' ' >> "$GEN_LOG"; echo >> "$GEN_LOG"
if [ -n "$GEN_FAIL" ] && [ "$(ls "$dir"/Abacus-*.dmg | wc -l)" -gt 1 ]; then exit 1; fi
cp "$GEN_FEED" "$out"
case "$GEN_FEED" in *deltas.xml)
  head -c 464862 /dev/zero > "$dir/Abacus0.18.0-0.17.0.delta"; head -c 12619254 /dev/zero > "$dir/Abacus0.18.0-0.16.0.delta" ;;
esac
`)
	feed, err := filepath.Abs("testdata/appcast-0.18.0.xml")
	must(t, err)
	feedD, err := filepath.Abs("testdata/appcast-0.18.0-deltas.xml")
	must(t, err)
	newDmg := filepath.Join(root, "Abacus-0.18.0-universal.dmg")
	f, err := os.Create(newDmg)
	must(t, err)
	must(t, f.Truncate(4745278)) // the length in the fixtures
	must(t, f.Close())
	run := func(name, feed string, extra ...string) (out, log, outDir string, err error) {
		d := filepath.Join(root, name)
		outDir = filepath.Join(d, "out")
		must(t, os.MkdirAll(filepath.Join(d, "prev"), 0o755))
		must(t, os.MkdirAll(outDir, 0o755))
		for _, v := range []string{"0.14.0", "0.15.0", "0.16.0", "0.17.0"} {
			content := v
			if name == "unreadable" && v == "0.16.0" {
				content = "oops"
			}
			must(t, os.WriteFile(filepath.Join(d, "prev", "Abacus-"+v+"-universal.dmg"), []byte(content), 0o644))
		}
		cmd := exec.Command("bash", "../../scripts/make-appcast.sh", "0.18.0", newDmg, filepath.Join(outDir, "appcast.xml"))
		cmd.Env = append(append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "SPARKLE_BIN="+bin, "SPARKLE_ED_PRIVATE_KEY=k",
			"PREVIOUS_DMG_DIR="+filepath.Join(d, "prev"), "TMPDIR="+d, "GEN_LOG="+filepath.Join(d, "gen.log"), "GEN_FEED="+feed), extra...)
		b, err := cmd.CombinedOutput()
		l, _ := os.ReadFile(filepath.Join(d, "gen.log"))
		return string(b), string(l), outDir, err
	}

	out, log, outDir, err := run("good", feedD)
	if err != nil || !strings.Contains(out, "2 deltas") {
		t.Fatalf("make-appcast with deltas: %v\n%s", err, out)
	}
	if strings.Count(log, "\n") != 1 || strings.Contains(log, "0.14.0") || !strings.Contains(log, "0.15.0") || !strings.Contains(log, "0.17.0") {
		t.Errorf("only the newest three earlier images (and the new one) go to generate_appcast once, got %q", log)
	}
	for _, n := range []string{"appcast.xml", "Abacus0.18.0-0.17.0.delta", "Abacus0.18.0-0.16.0.delta"} {
		if _, err := os.Stat(filepath.Join(outDir, n)); err != nil {
			t.Errorf("%s was not written next to the appcast: %v", n, err)
		}
	}

	out, log, _, err = run("unreadable", feed)
	if err != nil || !strings.Contains(out, "skipping the 0.16.0 disk image") || strings.Contains(log, "0.16.0") || !strings.Contains(log, "0.17.0") {
		t.Errorf("an unreadable earlier image is skipped with a warning: err=%v out=%q log=%q", err, out, log)
	}

	out, log, outDir, err = run("fail", feed, "GEN_FAIL=1")
	lines := strings.Split(strings.TrimSpace(log), "\n")
	if err != nil || len(lines) != 2 || strings.Contains(lines[1], "0.17.0") || !strings.Contains(out, "publishing the full disk image only") {
		t.Errorf("a failed generate_appcast falls back to the full image only: err=%v out=%q log=%q", err, out, log)
	}
	if m, _ := filepath.Glob(filepath.Join(outDir, "*.delta")); len(m) != 0 {
		t.Errorf("the fallback must publish no deltas, got %v", m)
	}
}

func TestMacAppConfigNamesTheFeedAndKey(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile("../../apps/mac/project.yml")
	must(t, err)
	for _, want := range []string{
		"SUFeedURL: https://github.com/andrew-bierman/abacus/releases/latest/download/appcast.xml",
		"SUPublicEDKey: ", "SUEnableAutomaticChecks: true", "CFBundleVersion: $(CURRENT_PROJECT_VERSION)",
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("project.yml lacks %q", want)
		}
	}
	if strings.Contains(string(b), "SUAutomaticallyUpdate") {
		t.Error("automatic install must stay the user's choice, off by default")
	}
	// The release stamps the same X.Y.Z into the marketing and build versions, so every release is newer than the last.
	p, err := os.ReadFile("../../apps/mac/scripts/package-native.sh")
	must(t, err)
	if !strings.Contains(string(p), `MARKETING_VERSION="$version" CURRENT_PROJECT_VERSION="$version"`) {
		t.Error("package-native.sh must stamp CURRENT_PROJECT_VERSION with the release version")
	}
}

func regexpDrop(s, re string) string { return regexp.MustCompile(re).ReplaceAllString(s, "") }
