// Command rexadapter is the standalone form of the rex machines.v1 adapter;
// in the abacus binary it runs as `abacus adapter rex`.
package main

import (
	"os"

	"github.com/andrew-bierman/abacus/adapters/rex/adapter"
)

func main() {
	os.Exit(rex.Run(os.Args[1:]))
}
