// Command sshadapter is the standalone form of the ssh machines.v1 adapter;
// in the abacus binary it runs as `abacus adapter ssh`.
package main

import (
	"os"

	"github.com/andrew-bierman/abacus/adapters/ssh/adapter"
)

func main() {
	os.Exit(ssh.Run(os.Args[1:]))
}
