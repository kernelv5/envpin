//go:build !windows

package redact

// encodingVariants returns other byte encodings of value that a child process may
// print. Only Windows has legacy console code pages, so there is nothing to add here.
func encodingVariants(string) [][]byte { return nil }
