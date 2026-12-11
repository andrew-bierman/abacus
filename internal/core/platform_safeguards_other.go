//go:build !unix

package core

// UnixSafeguardsAvailable reports whether this build provides the Unix locking,
// ownership, guarded file access, and process-group primitives used by Abacus.
const UnixSafeguardsAvailable = false
