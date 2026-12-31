package testhome

import (
	"os"
	"testing"
)

func TestClearLeakyEnv(t *testing.T) {
	for _, k := range []string{"ABACUS_HOME", "ABACUS_BD_DIR", "ABACUS_BD_BIN", "ABACUS_LAMBE_BIN", "ABACUS_ABTOP_BIN"} {
		t.Setenv(k, "/real/user/"+k)
	}
	t.Setenv("ABACUS_TRACKER_ADAPTER", "files") // not a leaky home var: kept
	clearLeakyEnv()
	for _, k := range []string{"ABACUS_HOME", "ABACUS_BD_DIR", "ABACUS_BD_BIN", "ABACUS_LAMBE_BIN", "ABACUS_ABTOP_BIN"} {
		if v := os.Getenv(k); v != "" {
			t.Errorf("%s = %q, want cleared", k, v)
		}
	}
	if os.Getenv("ABACUS_TRACKER_ADAPTER") != "files" {
		t.Error("clearLeakyEnv dropped ABACUS_TRACKER_ADAPTER")
	}
}
