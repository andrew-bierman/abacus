//go:build !unix

package core

import "os"

// UntrustedDir reports that this build cannot verify directory trust.
func UntrustedDir(os.FileInfo, int) string { return directoryTrustUnavailable }
