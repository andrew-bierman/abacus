//go:build race

package tui

// raceOn: this is a -race build, where the same work takes several times longer. The size grid is then the
// smaller one and a time budget is wider; a build without -race checks the full ones.
const raceOn = true
