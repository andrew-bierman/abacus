// Command gcadapter is the standalone form of the gc factory.v1 adapter;
// in the abacus binary it runs as `abacus adapter gc`.
package main

import (
	"os"

	"github.com/andrew-bierman/abacus/adapters/gc/adapter"
)

func main() {
	os.Exit(gc.Run(os.Args[1:]))
}
