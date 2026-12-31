// Package packfiles holds the built-in pack manifests, so an installed binary
// needs no source checkout and no directory can substitute its own.
package packfiles

import "embed"

// FS has one <name>/pack.json per built-in pack.
//
//go:embed */pack.json
var FS embed.FS
