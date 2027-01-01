package testhome

import "testing"

func TestAdapterReexecIsRecognised(t *testing.T) {
	if !isAdapterReexec([]string{"cli.test", "adapter", "lambe", "runs"}) || isAdapterReexec([]string{"cli.test", "-test.run=x"}) {
		t.Fatal("adapter re-exec detection is wrong")
	}
}
