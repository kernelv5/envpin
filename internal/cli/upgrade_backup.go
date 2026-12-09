package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// An upgrade backup holds everything needed to go back to the version before an upgrade:
// the old program and, when the server runs on this computer, its data folder, master key
// and config file, taken while the server was stopped. The client settings are saved too.
// There is one backup at a time, in <envpin folder>/upgrade-backup.
//
//	upgrade-backup/
//	  backup.json          what was saved and where it came from
//	  program/ep[.exe]
//	  server/config.yaml   server/master.key   server/data/...
//	  client/config.yaml
type backupManifest struct {
	From    string    `json:"from"`
	To      string    `json:"to"`
	Created time.Time `json:"created"`

	Exe string `json:"exe"` // where the program lives

	ServerConfig string `json:"server_config,omitempty"` // original paths; empty = not saved
	KeyFile      string `json:"key_file,omitempty"`
	DataDir      string `json:"data_dir,omitempty"`
	ServerLocal  bool   `json:"server_local"`  // a server's data was on this computer
	ServerWasUp  bool   `json:"server_was_up"` // it was running before the upgrade

	ClientConfig string `json:"client_config,omitempty"`
}

const backupManifestName = "backup.json"

func readBackup(root string) (*backupManifest, error) {
	b, err := os.ReadFile(filepath.Join(root, backupManifestName))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var m backupManifest
	if err := json.Unmarshal(b, &m); err != nil || m.From == "" || m.Exe == "" {
		return nil, fmt.Errorf("the backup in %s is damaged", root)
	}
	return &m, nil
}

// writeBackup saves the items named in m into a fresh backup folder. An earlier backup is
// replaced only after the new one is complete.
func writeBackup(root string, m *backupManifest) error {
	tmp := root + ".new"
	_ = os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return err
	}
	fail := func(err error) error { _ = os.RemoveAll(tmp); return err }

	if err := copyFile(m.Exe, filepath.Join(tmp, "program", filepath.Base(m.Exe)), 0o700); err != nil {
		return fail(fmt.Errorf("save the program: %w", err))
	}
	if m.ServerConfig != "" {
		if err := copyFile(m.ServerConfig, filepath.Join(tmp, "server", "config.yaml"), 0o600); err != nil {
			return fail(fmt.Errorf("save the server config: %w", err))
		}
	}
	if m.KeyFile != "" {
		if err := copyFile(m.KeyFile, filepath.Join(tmp, "server", "master.key"), 0o600); err != nil {
			return fail(fmt.Errorf("save the master key: %w", err))
		}
	}
	if m.DataDir != "" {
		if err := copyTree(m.DataDir, filepath.Join(tmp, "server", "data"), root); err != nil {
			return fail(fmt.Errorf("save the data folder: %w", err))
		}
	}
	if m.ClientConfig != "" {
		if err := copyFile(m.ClientConfig, filepath.Join(tmp, "client", "config.yaml"), 0o600); err != nil {
			return fail(fmt.Errorf("save the client settings: %w", err))
		}
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(filepath.Join(tmp, backupManifestName), b, 0o600); err != nil {
		return fail(err)
	}
	if err := os.RemoveAll(root); err != nil {
		return fail(fmt.Errorf("replace the earlier backup: %w", err))
	}
	if err := os.Rename(tmp, root); err != nil {
		return fail(err)
	}
	return nil
}

// restoreData puts the saved server data, key, config and client settings back.
// The server must be stopped.
func restoreData(root string, m *backupManifest) error {
	if m.DataDir != "" {
		saved := filepath.Join(root, "server", "data")
		aside := m.DataDir + ".before-rollback"
		_ = os.RemoveAll(aside)
		if exists(m.DataDir) {
			if err := renameRetry(m.DataDir, aside); err != nil {
				return fmt.Errorf("move the current data folder aside: %w", err)
			}
		}
		if err := copyTree(saved, m.DataDir, ""); err != nil {
			_ = os.RemoveAll(m.DataDir)
			_ = renameRetry(aside, m.DataDir)
			return fmt.Errorf("restore the data folder: %w", err)
		}
		_ = os.RemoveAll(aside)
	}
	if m.KeyFile != "" {
		if err := copyFile(filepath.Join(root, "server", "master.key"), m.KeyFile, 0o600); err != nil {
			return fmt.Errorf("restore the master key: %w", err)
		}
	}
	if m.ServerConfig != "" {
		if err := copyFile(filepath.Join(root, "server", "config.yaml"), m.ServerConfig, 0o600); err != nil {
			return fmt.Errorf("restore the server config: %w", err)
		}
	}
	if m.ClientConfig != "" {
		if err := copyFile(filepath.Join(root, "client", "config.yaml"), m.ClientConfig, 0o600); err != nil {
			return fmt.Errorf("restore the client settings: %w", err)
		}
	}
	return nil
}

// renameRetry renames, trying again for a few seconds: on Windows a server that was just
// stopped can keep its files open for a moment.
func renameRetry(from, to string) error {
	var err error
	for i := 0; i < 20; i++ {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return err
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src) //nolint:gosec // G304: paths of envpin's own files
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp := dst + ".tmp-envpin"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode) //nolint:gosec // G304: see above
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// copyTree copies the regular files under src to dst. A folder equal to skip (the backup
// itself) is left out.
func copyTree(src, dst, skip string) error {
	if !exists(src) {
		return os.MkdirAll(dst, 0o700)
	}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if skip != "" && d.IsDir() && (p == skip || p == skip+".new") {
			return filepath.SkipDir
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(target, 0o700)
		case d.Type().IsRegular():
			return copyFile(p, target, 0o600)
		default:
			return nil // links and devices are not envpin's
		}
	})
}

var errNoBackup = errors.New("there is no upgrade backup on this computer")
