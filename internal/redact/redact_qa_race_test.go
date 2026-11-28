//go:build race

package redact

// raceOn: timing thresholds are meaningless under the race detector (~20x slower).
const raceOn = true
