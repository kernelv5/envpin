//go:build !windows

package service

import "github.com/kernelv5/envpin/internal/shellquote"

// shq quotes a path for display in a bash/zsh command line.
func shq(s string) string { return shellquote.Quote(shellquote.Bash, s) }
