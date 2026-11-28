package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kernelv5/envpin/internal/client"
	"github.com/kernelv5/envpin/internal/crypto"
	"github.com/kernelv5/envpin/internal/secfile"
	"github.com/spf13/cobra"
)

func init() {
	register(newBackupCmd)
	register(newRestoreCmd)
}

const (
	backupPassphraseEnv = "ENVPIN_BACKUP_PASSPHRASE"
	minBackupPassphrase = 8
	maxBackupPassphrase = 1024
	// maxRestoreFile is the server's request cap (internal/server MaxBodyBytes).
	maxRestoreFile = 64 << 20
	// backupTimeout: Argon2id plus a large store can take longer than the default 30 s.
	backupTimeout = 10 * time.Minute
)

// backupPassphrase returns the passphrase from ENVPIN_BACKUP_PASSPHRASE or, when that is
// not set, from the terminal (asked twice for a new one) or one line of stdin.
func backupPassphrase(cmd *cobra.Command, forNew bool) (string, error) {
	if v := os.Getenv(backupPassphraseEnv); v != "" {
		return v, nil
	}
	if forNew {
		return promptNewSecret(cmd, "Backup passphrase")
	}
	return promptSecret(cmd, "Backup passphrase")
}

// adminOnly maps the errors both commands share; restore says whether err comes from restore.
func adminOnly(err error, restore bool) error {
	var ae *client.APIError
	if errors.As(err, &ae) && ae.Status == 403 {
		return &friendlyError{"administrator access required: use the token of an admin user (a token limited to some workspaces cannot back up or restore)", err}
	}
	if errors.As(err, &ae) && ae.Status == 413 {
		if restore {
			return &friendlyError{"the backup file is larger than the server accepts (64 MiB)", err}
		}
		return &friendlyError{"request too large", err}
	}
	return friendly(err)
}

func newBackupCmd() *cobra.Command {
	var out string
	var force bool
	cmd := &cobra.Command{
		Use:   "backup -o <file>",
		Short: "Write an encrypted backup of everything on the server (admin)",
		Long: `Writes one encrypted file with all workspaces, items and their history, users, tokens,
settings and the audit log. The file is encrypted with a backup passphrase you give (Argon2id +
AES-256-GCM); without that passphrase it cannot be restored. It can be restored on any server
with 'ep restore'.

The passphrase (8 to 1024 characters, no leading or trailing space) is asked twice, or read from
the ENVPIN_BACKUP_PASSPHRASE environment variable (for scripts), or from one line of stdin when
there is no terminal. The file is created readable by you only and an existing file is never
overwritten unless you pass --force. Needs an admin token that is not limited to some workspaces.`,
		Example: `  ep backup -o envpin-2026-11-25.etb
  ENVPIN_BACKUP_PASSPHRASE=... ep backup -o nightly.etb --force`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if out == "" {
				return errors.New("give the output file with -o <file>")
			}
			if !force {
				if _, err := os.Lstat(out); err == nil {
					return fmt.Errorf("%s already exists: choose another file or use --force to overwrite it", out)
				}
			}
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			pass, err := backupPassphrase(cmd, true)
			if err != nil {
				return err
			}
			if utf8.RuneCountInString(pass) < minBackupPassphrase {
				return fmt.Errorf("the backup passphrase must be at least %d characters", minBackupPassphrase)
			}
			if utf8.RuneCountInString(pass) > maxBackupPassphrase {
				return fmt.Errorf("the backup passphrase must be at most %d characters", maxBackupPassphrase)
			}
			if strings.TrimSpace(pass) != pass || strings.IndexFunc(pass, unicode.IsControl) >= 0 {
				return errors.New("the backup passphrase must not start or end with a space or contain control characters")
			}
			s.API.HTTP.Timeout = backupTimeout
			data, err := s.API.Backup(pass)
			if err != nil {
				return adminOnly(err, false)
			}
			if !crypto.IsPassphraseBlob(data) {
				return errors.New("the server did not return a backup (is this an ep server?)")
			}
			if force {
				err = secfile.WriteFile(out, data)
			} else {
				err = secfile.CreateFile(out, data)
				if errors.Is(err, os.ErrExist) {
					return fmt.Errorf("%s already exists: choose another file or use --force to overwrite it", out)
				}
			}
			if err != nil {
				return fmt.Errorf("cannot write %s: %w", out, err)
			}
			if global.JSON {
				return printJSON(cmd, map[string]any{"file": out, "bytes": len(data)})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Backup written to %s (%d bytes). Keep the passphrase safe: without it the backup cannot be restored.\n", out, len(data))
			return nil
		},
	}
	cmd.Flags().StringVarP(&out, "output", "o", "", "file to write the backup to (required)")
	cmd.Flags().BoolVar(&force, "force", false, "overwrite the file if it exists")
	return cmd
}

func newRestoreCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "restore <file>",
		Short: "Replace everything on the server with a backup (admin)",
		Long: `Restores a backup made by 'ep backup'. This REPLACES ALL data on the server
(workspaces, items, history, users, tokens, settings and the audit log) with the backup; nothing
is merged. Because users and tokens are replaced too, your current token stops working unless it
is also in the backup: log in again with 'ep login' or use a token from the backup. All web
sessions are ended.

The passphrase is asked for, or read from ENVPIN_BACKUP_PASSPHRASE. You are asked to confirm
unless you pass --yes. Needs an admin token that is not limited to some workspaces. A wrong
passphrase or damaged file changes nothing.`,
		Example: `  ep restore envpin-2026-11-25.etb
  ENVPIN_BACKUP_PASSPHRASE=... ep restore nightly.etb --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			file := args[0]
			data, err := readBackupFile(file)
			if err != nil {
				return err
			}
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			pass, err := backupPassphrase(cmd, false)
			if err != nil {
				return err
			}
			if pass == "" {
				return errors.New("the backup passphrase must not be empty")
			}
			if !yes {
				fmt.Fprintf(cmd.ErrOrStderr(), "This REPLACES ALL data on %s (workspaces, items, history, users, tokens, settings, audit log) with the backup %s.\n", s.Res.Server, file)
				ok, err := confirmPrompt(cmd, "Restore and replace everything?")
				if err != nil {
					return err
				}
				if !ok {
					return errors.New("restore cancelled; nothing was changed")
				}
			}
			s.API.HTTP.Timeout = backupTimeout
			if err := s.API.Restore(data, pass); err != nil {
				return adminOnly(err, true)
			}
			if global.JSON {
				return printJSON(cmd, map[string]any{"restored": true, "file": file, "bytes": len(data), "server": s.Res.Server})
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Restore complete. Users and tokens now match the backup; log in again if your token stopped working.")
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

// readBackupFile reads the file and checks it looks like a backup before anything is asked.
func readBackupFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		var pe *os.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > maxRestoreFile {
		return nil, fmt.Errorf("%s is larger than the server accepts (64 MiB)", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxRestoreFile+1))
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}
	if len(data) > maxRestoreFile {
		return nil, fmt.Errorf("%s is larger than the server accepts (64 MiB)", path)
	}
	if !crypto.IsPassphraseBlob(data) {
		return nil, fmt.Errorf("%s is not an ep backup file", path)
	}
	return data, nil
}
