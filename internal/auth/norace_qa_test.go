//go:build !race

package auth

// raceEnabled is true when the tests are built with -race.
const raceEnabled = false
