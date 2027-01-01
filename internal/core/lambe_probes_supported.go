//go:build linux || darwin

package core

// Keep this build selection aligned with adapters/lambe/module/identity_*.go.
const lambeProcessProbesAvailable = true
