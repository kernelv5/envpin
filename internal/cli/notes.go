package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"unicode"

	"github.com/kernelv5/envpin/internal/secfile"
	"github.com/spf13/cobra"
)

func init() { register(newNotesCmd) }

func newNotesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "notes",
		Short: "Add and edit private notes (opens your editor)",
		Long: `Notes are Markdown text kept next to your secrets. The body is as sensitive as a
secret: it is encrypted on the server, and the temporary file the editor works on is owner-only
and wiped and deleted as soon as the editor closes.

The editor is $VISUAL, then $EDITOR; by default Notepad on Windows and vi elsewhere.`,
	}
	cmd.AddCommand(newNotesAddCmd(), newNotesEditCmd())
	return cmd
}

func newNotesAddCmd() *cobra.Command {
	var (
		tags []string
		desc string
	)
	cmd := &cobra.Command{
		Use:   "add <title> [--tag t]... [--desc d]",
		Short: "Create a note in your editor",
		Example: `  ep notes add "Prod runbook" --tag ops
  EDITOR="code --wait" ep notes add ideas`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			title := strings.Join(args, " ")
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			ex, err := existingItem(s, title)
			if err != nil {
				return err
			}
			if ex != nil {
				return fmt.Errorf("%q already exists as a %s: use `ep notes edit` to change a note", title, ex.Type)
			}
			body, err := editNoteBody(cmd, "")
			if err != nil {
				return err
			}
			u := itemUpdate{Type: "note", Value: body}
			if cmd.Flags().Changed("tag") {
				u.Tags, u.TagsSet = tags, true
			}
			if cmd.Flags().Changed("desc") {
				u.Desc, u.DescSet = desc, true
			}
			it, created, err := putMerged(s, title, u, nil)
			if err != nil {
				return err
			}
			return reportPut(cmd, s, "note", title, it, created)
		},
	}
	cmd.Flags().StringArrayVar(&tags, "tag", nil, "tag to set (repeatable)")
	cmd.Flags().StringVar(&desc, "desc", "", "description (max 500 characters)")
	return cmd
}

func newNotesEditCmd() *cobra.Command {
	var (
		tags []string
		desc string
	)
	cmd := &cobra.Command{
		Use:   "edit <title> [--tag t]... [--desc d]",
		Short: "Edit an existing note in your editor",
		Long: `Opens the note's current text in your editor and saves the result as a new version.
Tags and description are kept unless --tag / --desc are given.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			title := strings.Join(args, " ")
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			// The body goes to an editor, so this is a reveal (logged) and not a plain read.
			cur, err := s.API.GetItem(s.Workspace, title, false, true)
			if err != nil {
				if itemNotFound(err) {
					return fmt.Errorf("note %q not found in workspace %q: use `ep notes add` to create it", title, s.Workspace)
				}
				return itemErr(err)
			}
			if cur.Type != "note" {
				return fmt.Errorf("%q is a %s, not a note: use `ep secrets set` to change it", title, cur.Type)
			}
			orig := normalizeNoteBody(cur.Value)
			body, err := editNoteBody(cmd, orig)
			if err != nil {
				return err
			}
			u := itemUpdate{Type: "note", Value: body}
			if cmd.Flags().Changed("tag") {
				u.Tags, u.TagsSet = tags, true
			}
			if cmd.Flags().Changed("desc") {
				u.Desc, u.DescSet = desc, true
			}
			if body == orig && !u.TagsSet && !u.DescSet {
				if global.JSON {
					return printJSON(cmd, map[string]any{"workspace": s.Workspace, "key": title, "changed": false})
				}
				_, err := fmt.Fprintf(cmd.OutOrStdout(), "No changes: note %q was not saved.\n", title)
				return err
			}
			it, created, err := putMerged(s, title, u, cur)
			if err != nil {
				return err
			}
			return reportPut(cmd, s, "note", title, it, created)
		},
	}
	cmd.Flags().StringArrayVar(&tags, "tag", nil, "tag to set (repeatable; replaces existing tags)")
	cmd.Flags().StringVar(&desc, "desc", "", "description (max 500 characters; \"\" clears it)")
	return cmd
}

// normalizeNoteBody strips a UTF-8 byte order mark and turns CRLF into LF, so notes written
// by Notepad and by Unix editors compare and store the same way.
func normalizeNoteBody(s string) string {
	s = strings.TrimPrefix(s, "\ufeff")
	return strings.ReplaceAll(s, "\r\n", "\n")
}

// editNoteBody lets the user edit text in their editor and returns the result.
// Empty (or whitespace-only) content aborts with "note not saved".
func editNoteBody(cmd *cobra.Command, initial string) (string, error) {
	raw, err := runEditorOn(cmd, initial)
	if err != nil {
		return "", err
	}
	body := normalizeNoteBody(raw)
	if strings.TrimSpace(body) == "" {
		return "", errors.New("note not saved: the content is empty")
	}
	return body, nil
}

// editorChoice is the editor to run. notepad marks the built-in Windows default (no $VISUAL
// or $EDITOR set): Notepad on Windows 11 is a hand-off stub that returns at once, so its
// exit says nothing about when editing is finished.
type editorChoice struct {
	argv    []string
	notepad bool
}

// chooseEditor picks the editor. Tests replace it.
var chooseEditor = func() (editorChoice, error) {
	argv, builtin, err := editorCommandInfo()
	return editorChoice{argv: argv, notepad: builtin}, err
}

// runEditorOn writes initial to an owner-only temporary file, runs the editor on it and
// returns the file content. The file is overwritten with zeros and deleted on every path
// (success, editor failure, error), because a note body is a secret.
func runEditorOn(cmd *cobra.Command, initial string) (content string, err error) {
	ch, err := chooseEditor()
	if err != nil {
		return "", err
	}
	if ch.notepad && !stdinIsTTY(cmd) {
		return "", errors.New("Notepad returns before you have finished editing and there is no terminal to wait on: set $VISUAL or $EDITOR to an editor that waits (for example EDITOR=\"code --wait\")")
	}
	argv := ch.argv
	f, err := os.CreateTemp("", "envpin-note-*.md")
	if err != nil {
		return "", fmt.Errorf("cannot create a temporary file for the editor: %w", err)
	}
	path := f.Name()
	f.Close()
	defer wipeAndRemove(path)
	// Restrict before any content is written.
	if err := secfile.Restrict(path); err != nil {
		return "", fmt.Errorf("cannot restrict the temporary file to your user: %w", err)
	}
	if initial != "" {
		if err := os.WriteFile(path, []byte(initial), 0o600); err != nil {
			return "", fmt.Errorf("cannot write the temporary file: %w", err)
		}
	}

	c := exec.Command(argv[0], append(append([]string{}, argv[1:]...), path)...)
	// Ctrl-C belongs to the editor while it runs; this process must survive it so the
	// temporary file is still wiped afterwards.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)

	if ch.notepad {
		// A GUI editor that may return immediately: start it, then wait for Enter.
		if err := c.Start(); err != nil {
			return "", editorStartError(argv[0], err)
		}
		fmt.Fprintln(cmd.ErrOrStderr(), "Edit the note in Notepad, save it and close the window, then press Enter here...")
		enter := make(chan error, 1)
		go func() {
			_, err := readLine(cmd.InOrStdin())
			enter <- err
		}()
		select {
		case err := <-enter:
			if err != nil {
				return "", errors.New("no Enter received: nothing was saved")
			}
		case <-sig:
			return "", errors.New("interrupted: nothing was saved")
		}
		// Do not wait for the process: it may be a stub, or still open on the saved file.
		_ = c.Process.Release()
	} else {
		c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := c.Run(); err != nil {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				return "", fmt.Errorf("the editor %q exited with an error: nothing was saved", argv[0])
			}
			return "", editorStartError(argv[0], err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("cannot read the edited file back: %w", err)
	}
	return string(data), nil
}

func editorStartError(name string, err error) error {
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("editor %q not found: set $VISUAL or $EDITOR to an editor that is installed", name)
	}
	return fmt.Errorf("cannot start the editor %q (%v): set $VISUAL or $EDITOR to one that works", name, unwrapExec(err))
}
func unwrapExec(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// wipeAndRemove overwrites path with zeros and deletes it. Best effort: it never fails the
// caller, but it always tries to remove the file.
func wipeAndRemove(path string) {
	if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
		if f, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
			zeros := make([]byte, 32<<10)
			for left := st.Size(); left > 0; {
				n := int64(len(zeros))
				if left < n {
					n = left
				}
				if _, err := f.Write(zeros[:n]); err != nil {
					break
				}
				left -= n
			}
			_ = f.Sync()
			_ = f.Close()
		}
	}
	_ = os.Remove(path)
}

// editorCommand returns the editor and its arguments: $VISUAL, $EDITOR, else Notepad on
// Windows and vi elsewhere.
func editorCommand() ([]string, error) {
	argv, _, err := editorCommandInfo()
	return argv, err
}

// editorCommandInfo is editorCommand plus whether the result is the built-in Windows
// default (Notepad, because neither $VISUAL nor $EDITOR is set).
func editorCommandInfo() ([]string, bool, error) {
	for _, name := range []string{"VISUAL", "EDITOR"} {
		v := strings.TrimSpace(os.Getenv(name))
		if v == "" {
			continue
		}
		// An unquoted path with spaces (C:\Program Files\...\editor.exe) is one program.
		//nolint:gosec // G703: v is the operator's own $VISUAL/$EDITOR, only stat'd to tell a path with spaces from a command line; nothing is read or written.
		if st, err := os.Stat(v); err == nil && st.Mode().IsRegular() {
			return []string{v}, false, nil
		}
		parts, err := splitCommandLine(v)
		if err != nil {
			return nil, false, fmt.Errorf("cannot parse $%s: %v", name, err)
		}
		if len(parts) > 0 {
			return parts, false, nil
		}
	}
	if runtime.GOOS == "windows" {
		return []string{"notepad"}, true, nil
	}
	return []string{"vi"}, false, nil
}

// splitCommandLine splits on spaces, honouring single and double quotes. Backslashes are
// literal (they are path separators on Windows).
func splitCommandLine(s string) ([]string, error) {
	var (
		parts []string
		cur   bytes.Buffer
		quote rune
		has   bool
	)
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, has = r, true
		case unicode.IsSpace(r):
			if has || cur.Len() > 0 {
				parts = append(parts, cur.String())
				cur.Reset()
				has = false
			}
		default:
			cur.WriteRune(r)
		}
	}
	if quote != 0 {
		return nil, errors.New("unterminated quote")
	}
	if has || cur.Len() > 0 {
		parts = append(parts, cur.String())
	}
	return parts, nil
}
