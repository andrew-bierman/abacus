// Command lambeadapter is the standalone form of the lambe factory.v1
// adapter; in the abacus binary it runs as `abacus adapter lambe`.
package main

import (
	"os"

	"github.com/andrew-bierman/abacus/adapters/lambe/adapter"
)

func main() {
	os.Exit(lambe.Run(os.Args[1:]))
}
