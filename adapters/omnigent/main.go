// Command omnigentadapter is the standalone form of the omnigent factory.v1
// adapter; in the abacus binary it runs as `abacus adapter omnigent`.
package main

import (
	"os"

	"github.com/andrew-bierman/abacus/adapters/omnigent/adapter"
)

func main() {
	os.Exit(omnigent.Run(os.Args[1:]))
}
