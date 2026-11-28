//go:build windows

package secfile

func umaskSet(m int) int { return 0 }
