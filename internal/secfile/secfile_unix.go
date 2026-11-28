//go:build !windows

package secfile

import "os"

func restrictFile(path string) error { return os.Chmod(path, 0o600) }

func restrictDir(path string) error {
	return os.Chmod(path, 0o700) //nolint:gosec // G302: a directory needs the owner execute bit; 0700 is owner-only
}

func isPrivate(path string) (bool, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	return fi.Mode().Perm()&0o077 == 0, nil
}
