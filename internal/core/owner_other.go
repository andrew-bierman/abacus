//go:build !unix

package core

import "os"

// ownerUID reports unknown ownership on builds without the Unix ownership check.
func ownerUID(os.FileInfo) (int, bool) { return 0, false }
