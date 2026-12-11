//go:build linux || darwin

package core

// Keep this build selection aligned with internal/lambe/identity_*.go.
const lambeProcessProbesAvailable = true
