//go:build !linux

package service

// AdoptInvokingUser is Linux-only (sudo --system installs); elsewhere it does nothing.
func AdoptInvokingUser(system bool) string { return "" }
