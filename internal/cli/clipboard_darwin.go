//go:build darwin

package cli

import (
	"errors"
	"os/exec"
)

func detectClipboard() (clipboard, error) {
	cp, err1 := exec.LookPath("pbcopy")
	paste, err2 := exec.LookPath("pbpaste")
	if err1 != nil || err2 != nil {
		return nil, errors.New("clipboard unavailable: pbcopy/pbpaste were not found")
	}
	return &execClipboard{
		label: "pbcopy",
		write: cmdSpec{name: cp},
		read:  cmdSpec{name: paste},
	}, nil
}
