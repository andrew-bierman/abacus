//go:build !linux && !darwin

package lambe

import (
	"os"
	"testing"
)

func TestPlatformSafeguardLambeDiscovery(t *testing.T) {
	t.Run("default_liveness_without_identity", func(t *testing.T) {
		dir := t.TempDir()
		desc := baseDesc("self", "")
		desc.PID = os.Getpid()
		desc.Identity = ""
		writeDescriptor(t, dir, "stateapi-self.json", desc)
		opts := DiscoverOptions{StateDir: dir}
		if got := DiscoverAll(opts); len(got) != 0 {
			t.Fatal("default probes admitted a candidate whose liveness could not be verified")
		}
		opts.PidAlive = func(pid int) bool { return pid == desc.PID }
		if got := DiscoverAll(opts); len(got) != 1 || got[0].PID != desc.PID {
			t.Fatal("positive liveness did not admit the descriptor without identity")
		}
	})

	t.Run("default_identity_with_positive_liveness", func(t *testing.T) {
		dir := t.TempDir()
		desc := baseDesc("self", "")
		desc.PID = os.Getpid()
		writeDescriptor(t, dir, "stateapi-self.json", desc)
		opts := DiscoverOptions{
			StateDir: dir,
			PidAlive: func(pid int) bool { return pid == desc.PID },
		}
		if got := DiscoverAll(opts); len(got) != 0 {
			t.Fatal("default identity probe admitted a candidate whose identity could not be verified")
		}
		opts.Identity = func(int) (string, error) { return desc.Identity, nil }
		if got := DiscoverAll(opts); len(got) != 1 || got[0].Identity != desc.Identity {
			t.Fatal("verified identity and liveness did not admit the descriptor")
		}
	})
}
