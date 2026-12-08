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

func TestMacAppConfigNamesTheFeedAndKey(t *testing.T) {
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
