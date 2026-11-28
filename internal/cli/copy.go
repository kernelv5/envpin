package cli

import (
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/secfile"
	"github.com/spf13/cobra"
)

func init() {
	register(newCopyCmd)
	register(newClipboardClearCmd)
}

// spawnClipboardClear starts the detached helper that clears the clipboard later.
// Tests replace it.
var spawnClipboardClear = startClipboardClearHelper

// clipboardMarkerPath is the file that records the generation (a random nonce, not a
// secret) of the latest `copy`. Tests replace it.
var clipboardMarkerPath = func() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "envpin", "clipboard-gen"), nil
}

// newClipboardGeneration records a fresh generation nonce for the copy that just happened and
// returns it. Each copy has its own nonce, so the helper of an earlier copy of the same value
// can tell it is stale and leaves the clipboard to the later copy's helper. On failure it
// returns "" and the helper falls back to comparing the value hash only.
func newClipboardGeneration() string {
	raw, err := crypto.RandomBytes(16)
	if err != nil {
		return ""
	}
	nonce := hex.EncodeToString(raw)
	path, err := clipboardMarkerPath()
	if err != nil {
		return ""
	}
	if err := secfile.WriteFile(path, []byte(nonce+"\n")); err != nil {
		return ""
	}
	return nonce
}

// clipboardGenerationCurrent returns the check the helper runs before clearing: false only
// when the marker file exists and holds a different nonce (a newer copy took over). An empty
// nonce, a missing or unreadable marker all mean "cannot tell": clear by value hash alone.
func clipboardGenerationCurrent(nonce string) func() bool {
	return func() bool {
		if nonce == "" {
			return true
		}
		path, err := clipboardMarkerPath()
		if err != nil {
			return true
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return true
		}
		return strings.TrimSpace(string(data)) == nonce
	}
}

func startClipboardClearHelper(after time.Duration, hash, nonce string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{"__clipboard-clear", "--after", after.String(), "--hash", hash}
	if nonce != "" {
		args = append(args, "--nonce", nonce)
	}
	c := exec.Command(exe, args...)
	c.Stdin, c.Stdout, c.Stderr = nil, nil, nil
	detach(c)
	if err := c.Start(); err != nil {
		return err
	}
	// Do not wait: the helper outlives this command.
	return c.Process.Release()
}

func newCopyCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "copy <KEY>",
		Short: "Copy a value to the clipboard; it is cleared after 20 seconds",
		Long: `Copies the clear value of one item to the clipboard (security mode does not matter: copying
is the point). A detached helper clears the clipboard after 20 seconds (client config
clipboard_clear), but only if it still holds that value, so something you copied meanwhile stays.
Run-only tokens never get values.`,
		Example: `  ep copy DB_PASSWORD`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			key := args[0]
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			cb, err := systemClipboard()
			if err != nil {
				return err
			}
			// Copying is a reveal, and is logged as one.
			it, err := s.API.GetItem(s.Workspace, key, false, true)
			if err != nil {
				return itemErr(err)
			}
			warnExpired(cmd, *it)
			if err := cb.Write(it.Value); err != nil {
				return fmt.Errorf("cannot copy to the clipboard: %w", err)
			}
			after := s.Res.ClipboardClear
			hash := valueHash(it.Value)
			cleared := true
			nonce := newClipboardGeneration() // after the write: a failed copy must not retire an older helper
			if err := spawnClipboardClear(after, hash, nonce); err != nil {
				cleared = false
				fmt.Fprintf(cmd.ErrOrStderr(), "Warning: could not start the auto-clear helper (%v): clear the clipboard yourself.\n", err)
			}
			if global.JSON {
				return printJSON(cmd, map[string]any{
					"workspace": s.Workspace, "key": key, "copied": true,
					"auto_clear": cleared, "clear_after": after.String(),
				})
			}
			if cleared {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "Copied %s to the clipboard; it will be cleared in %s.\n", sanitize(key), after)
			} else {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "Copied %s to the clipboard.\n", sanitize(key))
			}
			return err
		},
	}
}

// newClipboardClearCmd is the hidden helper `copy` starts: it sleeps, then clears the
// clipboard if it still holds the copied value (identified by its SHA-256, never the value).
func newClipboardClearCmd() *cobra.Command {
	var (
		after       time.Duration
		hash, nonce string
	)
	cmd := &cobra.Command{
		Use:    "__clipboard-clear",
		Short:  "internal: clear the clipboard after a delay",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cb, err := systemClipboard()
			if err != nil {
				return err
			}
			_, err = clearClipboardIfUnchanged(cb, after, hash, time.Sleep, clipboardGenerationCurrent(nonce))
			return err
		},
	}
	cmd.Flags().DurationVar(&after, "after", 20*time.Second, "delay before clearing")
	cmd.Flags().StringVar(&hash, "hash", "", "SHA-256 (hex) of the copied value")
	cmd.Flags().StringVar(&nonce, "nonce", "", "generation of the copy this helper belongs to")
	return cmd
}
