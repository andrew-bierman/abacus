package core

import "testing"

func TestHideBuiltInPaths(t *testing.T) {
	for in, want := range map[string]string{
		"bd version 1.3.4 (7ef2fd05e) at /var/folders/37/x/T/abacus-tools-3615532655/bd": "built in, version 1.3.4",
		"could not run /var/folders/37/x/T/abacus-tools-12/lambe: denied":                "could not run built in: denied",
		"no config at /home/me/.config/x.json":                                           "no config at /home/me/.config/x.json",
	} {
		if got := HideBuiltInPaths(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestProductLabel(t *testing.T) {
	if ProductLabel("lambe", "bd") != "task tracker" || ProductLabel("beads-lease", "actor") != "actor" || ProductLabel("lambe", "harness") != "agent runner" {
		t.Fatal("labels")
	}
}
