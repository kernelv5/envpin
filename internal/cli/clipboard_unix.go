//go:build !windows && !darwin

package cli

import (
	"errors"
	"os"
	"os/exec"
)

// detectClipboard picks wl-copy/wl-paste on Wayland, else xclip or xsel on X11.
func detectClipboard() (clipboard, error) {
	has := func(name string) (string, bool) {
		p, err := exec.LookPath(name)
		return p, err == nil
	}
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		wc, ok1 := has("wl-copy")
		wp, ok2 := has("wl-paste")
		if ok1 && ok2 {
			return &execClipboard{
				label: "wl-copy",
				write: cmdSpec{name: wc},
				read:  cmdSpec{wp, []string{"--no-newline"}},
				clear: &cmdSpec{wc, []string{"--clear"}},
			}, nil
		}
	}
	if os.Getenv("DISPLAY") != "" {
		if p, ok := has("xclip"); ok {
			return &execClipboard{
				label: "xclip",
				write: cmdSpec{p, []string{"-selection", "clipboard", "-in"}},
				read:  cmdSpec{p, []string{"-selection", "clipboard", "-out"}},
			}, nil
		}
		if p, ok := has("xsel"); ok {
			return &execClipboard{
				label: "xsel",
				write: cmdSpec{p, []string{"--clipboard", "--input"}},
				read:  cmdSpec{p, []string{"--clipboard", "--output"}},
				clear: &cmdSpec{p, []string{"--clipboard", "--clear"}},
			}, nil
		}
	}
	return nil, errors.New("no clipboard available: install wl-clipboard (Wayland), xclip or xsel (X11), and run in a graphical session")
}
