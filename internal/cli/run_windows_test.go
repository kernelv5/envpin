//go:build windows

package cli

// waitTerm is only used by the Unix signal test.
func waitTerm(string) {}

// countInt is only used by the Unix signal test.
func countInt(string, string) {}

// spawnTree and termMarker are only used by the Unix signal tests.
func spawnTree(string, string) {}

func termMarker(string, string) {}

func stubborn(string) {}
