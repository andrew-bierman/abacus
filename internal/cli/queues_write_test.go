package cli

import "testing"

func TestShellLineExpandsNothing(t *testing.T) {
	got := shellLine([]string{"abacus", "p#1", "--reason", "it's $(id) `id`", ""})
	want := "abacus p#1 --reason 'it'\\''s $(id) `id`' ''"
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
