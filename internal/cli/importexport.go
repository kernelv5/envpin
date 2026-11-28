package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kernelv5/envpin/internal/secfile"
	"github.com/spf13/cobra"
)

func init() {
	register(newImportCmd)
	register(newExportCmd)
}

// maxImportFile mirrors the server's import body cap.
const maxImportFile = 16 << 20

// transferTimeout bounds a whole import or export request (the default 30 s is for small calls).
const transferTimeout = 10 * time.Minute

// importFormat picks the server-side format from the file extension; "" lets the server detect it.
func importFormat(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		return "json"
	case ".env":
		return "env"
	}
	return ""
}

func newImportCmd() *cobra.Command {
	var (
		tags      []string
		overwrite bool
	)
	cmd := &cobra.Command{
		Use:   "import <file> [--tag t]... [--overwrite]",
		Short: "Import a .env or .json file into the selected workspace",
		Long: `Reads a .env file (comments, quotes and an "export " prefix are understood) or a JSON file
({"KEY":"value"}, a list of items, or the output of 'ep export --format json') and stores
every entry in the selected workspace. The format comes from the extension (.env, .json) and is
detected from the content otherwise.

Keys that already exist are skipped unless you pass --overwrite, which stores a new version
(never for a value that is identical, and never changing a secret into a note or the reverse).
Entries with an empty value are skipped with a warning. Every --tag is added to every imported
item. The whole file is checked first and then stored in one step: if anything in it is invalid,
nothing is imported and the offending keys or line numbers are listed. UTF-8 and UTF-16 files
(such as the output of PowerShell 5.1's ">") are accepted.`,
		Example: `  ep import .env
  ep import prod.env --tag prod --tag imported
  ep import secrets.json --overwrite -w staging`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := args[0]
			data, err := readImportFile(path)
			if err != nil {
				return err
			}
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			// The server writes the whole file in one transaction, but a big file can still take
			// a while to upload and check.
			s.API.HTTP.Timeout = transferTimeout
			res, err := s.API.Import(s.Workspace, data, importFormat(path), tags, overwrite)
			if err != nil {
				return friendly(err)
			}
			if global.JSON {
				return printJSON(cmd, res)
			}
			out := cmd.OutOrStdout()
			unchanged := ""
			if len(res.Unchanged) > 0 {
				unchanged = fmt.Sprintf("unchanged %d, ", len(res.Unchanged))
			}
			skipped := fmt.Sprintf("skipped %d", len(res.Skipped))
			if len(res.Skipped) > 0 && !overwrite {
				skipped += " (already exist; use --overwrite)"
			}
			fmt.Fprintf(out, "Imported %d, updated %d, %s%s into workspace %q.\n",
				len(res.Imported), len(res.Updated), unchanged, skipped, sanitize(res.Workspace))
			for _, w := range res.Warnings {
				fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s\n", sanitize(w))
			}
			if global.Verbose {
				for _, g := range []struct {
					label string
					keys  []string
				}{{"imported", res.Imported}, {"updated", res.Updated}, {"unchanged", res.Unchanged}, {"skipped", res.Skipped}} {
					for _, k := range g.keys {
						fmt.Fprintf(out, "  %-9s %s\n", g.label, sanitize(k))
					}
				}
			}
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&tags, "tag", nil, "tag to add to every imported item (repeatable)")
	cmd.Flags().BoolVar(&overwrite, "overwrite", false, "replace keys that already exist (as a new version)")
	return cmd
}

func readImportFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		var pe *os.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}
	if st.IsDir() {
		return nil, fmt.Errorf("%s is a directory: give a .env or .json file", path)
	}
	if st.Size() > maxImportFile {
		return nil, fmt.Errorf("%s is larger than the 16 MiB import limit", path)
	}
	buf, err := io.ReadAll(io.LimitReader(f, maxImportFile+1))
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}
	if len(buf) > maxImportFile {
		return nil, fmt.Errorf("%s is larger than the 16 MiB import limit", path)
	}
	if len(buf) == 0 {
		return nil, fmt.Errorf("%s is empty", path)
	}
	return buf, nil
}

func newExportCmd() *cobra.Command {
	var (
		format string
		tags   []string
		typ    string
		out    string
		yes    bool
		force  bool
	)
	cmd := &cobra.Command{
		Use:   "export [--format env|json] [--tag t]... [--type secret|note] [-o file]",
		Short: "Export the selected workspace as a .env or JSON file (clear text)",
		Long: `Writes the matching items of the selected workspace as a .env file (secrets only; notes are
left out) or as JSON (full item format, notes included). Several --tag flags must ALL match.

The output contains your secrets in CLEAR TEXT, so you are asked to confirm first (--yes skips the
question; without a terminal --yes is required). With -o the file is created readable by you only and
an existing file is never overwritten unless you pass --force; without -o the text goes to stdout.

In Windows PowerShell 5.1 use -o FILE rather than > : 5.1 re-encodes redirected output and garbles
non-ASCII values.`,
		Example: `  ep export -o backup.env
  ep export --format json --tag prod -o prod.json
  ep export --yes -o .env`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if format != "env" && format != "json" {
				return errors.New(`--format must be "env" or "json"`)
			}
			if typ != "" && typ != "secret" && typ != "note" {
				return errors.New(`--type must be "secret" or "note"`)
			}
			if out != "" && !force {
				if _, err := os.Lstat(out); err == nil {
					return fmt.Errorf("%s already exists: choose another file or use --force to overwrite it", out)
				}
			}
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.ErrOrStderr(), "The export contains secrets in CLEAR TEXT.")
			if !yes {
				if !stdinIsTTY(cmd) {
					return errors.New("refusing to export secrets in clear text without confirmation: no terminal to ask on, pass --yes to confirm")
				}
				ok, err := confirmPrompt(cmd, fmt.Sprintf("Export workspace %q in clear text?", sanitize(s.Workspace)))
				if err != nil {
					return err
				}
				if !ok {
					return errors.New("export cancelled")
				}
			}
			s.API.HTTP.Timeout = transferTimeout
			data, err := s.API.Export(s.Workspace, format, tags, typ)
			if err != nil {
				return itemErr(err)
			}
			if out == "" {
				_, err := cmd.OutOrStdout().Write(data)
				return err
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
				return printJSON(cmd, map[string]any{"workspace": s.Workspace, "format": format, "file": out, "bytes": len(data)})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Exported workspace %q (%s, %d bytes) to %s. The file is clear text, readable by you only: delete it when done.\n",
				sanitize(s.Workspace), format, len(data), sanitize(out))
			return nil
		},
	}
	cmd.Flags().StringVar(&format, "format", "env", "output format: env or json")
	cmd.Flags().StringArrayVar(&tags, "tag", nil, "only items with this tag (repeatable; all must match)")
	cmd.Flags().StringVar(&typ, "type", "", "only items of this type: secret or note")
	cmd.Flags().StringVarP(&out, "output", "o", "", "write to this file instead of stdout")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	cmd.Flags().BoolVar(&force, "force", false, "overwrite the output file if it exists")
	return cmd
}
