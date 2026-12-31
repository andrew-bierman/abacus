// Command tailscaleadapter is the standalone form of the tailscale machines.v1 adapter;
// in the abacus binary it runs as `abacus adapter tailscale`.
package main

import (
	"os"

	"github.com/andrew-bierman/abacus/adapters/tailscale/adapter"
)

func main() {
	os.Exit(tailscale.Run(os.Args[1:]))
}
