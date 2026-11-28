//go:build !linux

package cli

func lockChildThread() (unlock func()) { return func() {} }
