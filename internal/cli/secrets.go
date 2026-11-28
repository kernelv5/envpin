package cli

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kernelv5/envpin/internal/client"
	"github.com/kernelv5/envpin/internal/mask"
	"github.com/kernelv5/envpin/internal/wire"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func init() { register(newSecretsCmd) }

// stdoutIsTTY reports whether the command writes to a terminal. It is a variable so tests
// can simulate one.
var stdoutIsTTY = func(cmd *cobra.Command) bool {
	f, ok := cmd.OutOrStdout().(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// itemSecretKeyRe is the secret key rule of SPEC 3: a valid environment variable name.
var itemSecretKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// validateSecretKey gives a friendly client-side error before the server says no.
func validateSecretKey(key string) error {
	if key == "" || len(key) > 256 || !itemSecretKeyRe.MatchString(key) {
		return fmt.Errorf("invalid secret key %q: use a valid environment variable name (letters, digits and _, not starting with a digit, up to 256 characters)", key)
	}
	return nil
}

// ---- helpers shared by secrets, notes, show, copy and generate ----

// itemErr turns an API error into a user-facing message. A 403 from a run-only token on a
// value-returning route gets the run-only explanation; everything else goes through friendly.
func itemErr(err error) error {
	var ae *client.APIError
	if errors.As(err, &ae) && ae.Status == http.StatusForbidden && strings.Contains(strings.ToLower(ae.Message), "run-only") {
		return &friendlyError{"this token is run-only: values are never returned; use `ep run`", err}
	}
	return friendly(err)
}

func itemNotFound(err error) bool {
	var ae *client.APIError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

// itemDisplayValue is the value text a human may see (SPEC 6): sensitive values are masked
// (first 4 characters + ********, fully masked when shorter than 12) unless security is off;
// non-sensitive values are shown as they are. A value the server already masked is not
// masked twice.
func itemDisplayValue(it wire.Item, securityOff bool) string {
	if !it.Sensitive || securityOff || it.Masked {
		return it.Value
	}
	return mask.Value(it.Value)
}

// itemForOutput copies it for JSON output with the value as displayed to a human.
func itemForOutput(it wire.Item, securityOff bool) wire.Item {
	out := it
	out.Value = itemDisplayValue(it, securityOff)
	out.Masked = it.Sensitive && !securityOff
	if out.Tags == nil {
		out.Tags = []string{}
	}
	return out
}

// itemResult copies it for the reply of a write command: the value we were just given is
// never echoed, so a sensitive value becomes the fixed mask.
func itemResult(it wire.Item) wire.Item {
	out := it
	if it.Sensitive {
		out.Value = mask.Stars
		out.Masked = true
	}
	if out.Tags == nil {
		out.Tags = []string{}
	}
	return out
}

// parseExpiry parses --expires. A date (YYYY-MM-DD) means "valid through that day": it is
// stored as 00:00 UTC of the following day, so the item is flagged expired only once the
// date is over. Anything else must be a full RFC 3339 time (exact instant).
// An empty string means "no expiry" and returns nil.
func parseExpiry(s string) (*time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	if d, err := time.Parse("2006-01-02", s); err == nil {
		t := d.AddDate(0, 0, 1).UTC()
		return &t, nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		t = t.UTC()
		return &t, nil
	}
	return nil, fmt.Errorf("invalid --expires %q: use a date like 2027-01-31 or an RFC 3339 time like 2027-01-31T18:00:00Z", s)
}

// expiryLabel renders an expiry for tables. A midnight-UTC instant is the end of the
// previous day (that is how a plain date is stored), so the date shown is the last valid
// day; any other instant is shown with its UTC time.
func expiryLabel(t time.Time) string {
	t = t.UTC()
	if t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0 && t.Nanosecond() == 0 {
		return t.AddDate(0, 0, -1).Format("2006-01-02")
	}
	return t.Format("2006-01-02 15:04") + "Z"
}

func itemExpired(it wire.Item, now time.Time) bool {
	return it.Expired || (it.ExpiresAt != nil && !it.ExpiresAt.After(now))
}

// warnExpired prints a warning on stderr when the item is past its expiry.
func warnExpired(cmd *cobra.Command, it wire.Item) {
	if itemExpired(it, time.Now()) {
		when := ""
		if it.ExpiresAt != nil {
			when = " on " + expiryLabel(*it.ExpiresAt)
		}
		fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %q is expired (expired%s).\n", it.Key, when)
	}
}

// oneLine makes a value safe for a table cell: first line only, tabs and carriage returns
// flattened, truncated to max runes, with "…" marking anything cut.
func oneLine(v string, max int) string {
	cut := false
	if i := strings.IndexAny(v, "\r\n"); i >= 0 {
		v, cut = v[:i], true
	}
	v = strings.ReplaceAll(v, "\t", " ")
	if utf8.RuneCountInString(v) > max {
		v = string([]rune(v)[:max])
		cut = true
	}
	if cut {
		v += "…"
	}
	return v
}

// tableCell makes a value or name safe for a table: first line only, truncated, and every
// control character (ESC, CR, bidi overrides, ...) shown as a visible escape.
func tableCell(v string, max int) string { return sanitize(oneLine(v, max)) }

// existingItem fetches the item's metadata (masked: the clear value is never requested).
// It returns nil, nil when the key does not exist.
func existingItem(s *session, key string) (*wire.Item, error) {
	it, err := s.API.GetItem(s.Workspace, key, true, false)
	if err != nil {
		if itemNotFound(err) {
			// A missing (or invisible) workspace is also a 404; the server's message for it is
			// "workspace not found", while a missing item reads "not found: item ...".
			var ae *client.APIError
			if errors.As(err, &ae) && strings.HasPrefix(strings.ToLower(ae.Message), "workspace") {
				return nil, fmt.Errorf("workspace %q not found", s.Workspace)
			}
			return nil, nil
		}
		return nil, itemErr(err)
	}
	return it, nil
}

// itemUpdate describes one create-or-update. Fields with a *Set flag replace what the item
// already has; fields without it keep the existing value (or the default for a new item),
// so a value-only update never wipes tags, description, expiry or sensitivity.
type itemUpdate struct {
	Type       string // wire type: "secret" or "note"
	Value      string
	Tags       []string
	TagsSet    bool
	Desc       string
	DescSet    bool
	Expires    *time.Time
	ExpiresSet bool
	Plain      bool // sensitive=false when true
	PlainSet   bool
}

// putMerged writes the item, merging with ex (the existing item, or nil).
func putMerged(s *session, key string, u itemUpdate, ex *wire.Item) (*wire.Item, bool, error) {
	sensitive := true
	body := wire.PutItem{Value: u.Value, Type: u.Type}
	if ex != nil {
		sensitive = ex.Sensitive
		body.Tags, body.Description, body.ExpiresAt = ex.Tags, ex.Description, ex.ExpiresAt
	}
	if u.TagsSet {
		body.Tags = u.Tags
	}
	if u.DescSet {
		body.Description = u.Desc
	}
	if u.ExpiresSet {
		body.ExpiresAt = u.Expires
	}
	if u.PlainSet {
		sensitive = !u.Plain
	}
	body.Sensitive = &sensitive
	it, created, err := s.API.PutItem(s.Workspace, key, body)
	if err != nil {
		return nil, false, itemErr(err)
	}
	return it, created, nil
}

// ---- secrets command ----

func newSecretsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "secret",
		Aliases: []string{"secrets"},
		Short:   "Create, read, delete and roll back secrets",
		Long: `Manage the secrets of the selected workspace (use --workspace for one call).
Sensitive values are masked on screen unless ENVPIN_SECURITY=off is set for this shell session.`,
	}
	cmd.AddCommand(newSecretsSetCmd(), newSecretsGetCmd(), newSecretsDeleteCmd(), newSecretsHistoryCmd(), newSecretsRollbackCmd())
	addSecretsSubcommands(cmd)
	return cmd
}

func newSecretsSetCmd() *cobra.Command {
	var (
		tags    []string
		desc    string
		expires string
		plain   bool
	)
	cmd := &cobra.Command{
		Use:   "set <KEY> [value] [--tag t]... [--desc d] [--expires 2027-01-31] [--plain]",
		Short: "Create or update a secret",
		Long: `Creates the secret, or updates it (a new version) if it exists.

With no value argument the value is read with hidden input. Prefer that: a value given as an
argument ends up in your shell history and in the process list. Piped input is read as one line.

When updating, tags, description, expiry and sensitivity are kept unless you pass the
matching flag: --tag replaces all tags, --desc "" clears the description, --expires "" clears
the expiry, --plain=false makes a plain item sensitive again.

--expires takes a date (2027-01-31: the secret is valid through that whole day, UTC, and is
stored as the start of the next day) or a full RFC 3339 time (2027-01-31T18:00:00Z).
--plain marks the value as not sensitive (shown in clear text, e.g. LOG_LEVEL).`,
		Example: `  ep secret set DB_PASSWORD                      # prompts, input hidden
  ep secret set LOG_LEVEL debug --plain --tag backend
  ep secret set API_KEY --tag backend --expires 2027-01-31 --desc "Stripe live key"`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			key := args[0]
			if err := validateSecretKey(key); err != nil {
				return err
			}
			u := itemUpdate{Type: "secret"}
			fl := cmd.Flags()
			if fl.Changed("tag") {
				u.Tags, u.TagsSet = tags, true
			}
			if fl.Changed("desc") {
				u.Desc, u.DescSet = desc, true
			}
			if fl.Changed("expires") {
				t, err := parseExpiry(expires)
				if err != nil {
					return err
				}
				u.Expires, u.ExpiresSet = t, true
				if t != nil && !t.After(time.Now()) {
					fmt.Fprintln(cmd.ErrOrStderr(), "Warning: that expiry is in the past; the secret will be flagged expired right away.")
				}
			}
			if fl.Changed("plain") {
				u.Plain, u.PlainSet = plain, true
			}
			if len(args) == 2 {
				u.Value = args[1]
			} else {
				v, err := promptNewSecret(cmd, "Value for "+key)
				if err != nil {
					return err
				}
				u.Value = v
			}
			if u.Value == "" {
				return errors.New("the value is empty: nothing saved")
			}
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			ex, err := existingItem(s, key)
			if err != nil {
				return err
			}
			if ex != nil && ex.Type != "secret" {
				return fmt.Errorf("%q already exists as a %s, not a secret: choose another key", key, ex.Type)
			}
			it, created, err := putMerged(s, key, u, ex)
			if err != nil {
				return err
			}
			return reportPut(cmd, s, "secret", key, it, created)
		},
	}
	cmd.Flags().StringArrayVar(&tags, "tag", nil, "tag to set (repeatable; replaces existing tags on update)")
	cmd.Flags().StringVar(&desc, "desc", "", "description (max 500 characters)")
	cmd.Flags().StringVar(&expires, "expires", "", "expiry: YYYY-MM-DD (valid through that day, UTC) or RFC 3339")
	cmd.Flags().BoolVar(&plain, "plain", false, "not sensitive: show the value in clear text")
	return cmd
}

// reportPut prints the result of a create/update without ever echoing the value.
func reportPut(cmd *cobra.Command, s *session, kind, key string, it *wire.Item, created bool) error {
	if global.JSON {
		return printJSON(cmd, itemResult(*it))
	}
	verb := "Updated"
	if created {
		verb = "Created"
	}
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s %s %q (version %d) in workspace %q.\n", verb, kind, key, it.Version, s.Workspace)
	return err
}

func newSecretsGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <KEY>",
		Short: "Print one value (masked unless security is off)",
		Long: `Prints the value of one item. Sensitive values are masked (first 4 characters then ********,
fully masked when shorter than 12 characters); non-sensitive values show in clear text.
With ENVPIN_SECURITY=off (see ` + "`ep security off`" + `) the clear value is printed.
Run-only tokens never get values: use ` + "`ep run`" + `.`,
		Example: `  ep secret get DB_PASSWORD
  ep secret get LOG_LEVEL`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			key := args[0]
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			off := securityOff()
			// Ask for the masked form first, so a sensitive clear value only reaches this
			// process when it is going to be printed.
			it, err := s.API.GetItem(s.Workspace, key, true, false)
			if err != nil {
				return itemErr(err)
			}
			if it.Sensitive && off {
				if it, err = s.API.GetItem(s.Workspace, key, false, true); err != nil {
					return itemErr(err)
				}
			}
			warnExpired(cmd, *it)
			if global.JSON {
				return printJSON(cmd, itemForOutput(*it, off))
			}
			val := itemDisplayValue(*it, off)
			// Exact bytes only for a clear value going to a pipe or file ($(ep secret get K)).
			// On a terminal, and for any masked value, control characters are made visible so a
			// stored value cannot drive the terminal.
			if (it.Sensitive && !off) || stdoutIsTTY(cmd) {
				val = sanitize(val)
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), val)
			return err
		},
	}
}

func newSecretsDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <KEY>",
		Short: "Delete a secret (asks first)",
		Example: `  ep secret delete OLD_KEY
  ep secret delete OLD_KEY --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			key := args[0]
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			if !yes {
				ok, err := confirmPrompt(cmd, fmt.Sprintf("Delete %q from workspace %q?", key, s.Workspace))
				if err != nil {
					return err
				}
				if !ok {
					return errors.New("aborted: nothing was deleted")
				}
			}
			if err := s.API.DeleteItem(s.Workspace, key); err != nil {
				return itemErr(err)
			}
			if global.JSON {
				return printJSON(cmd, map[string]any{"workspace": s.Workspace, "key": key, "deleted": true})
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Deleted %q from workspace %q.\n", key, s.Workspace)
			return err
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

func newSecretsHistoryCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "history <KEY>",
		Short: "List the last versions of a secret (values masked unless security is off)",
		Long: `Lists the kept versions (the last 10), newest first. Use ` + "`ep secret rollback <KEY> --version n`" + `
to restore one.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			key := args[0]
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			off := securityOff()
			vs, err := s.API.Versions(s.Workspace, key, !off)
			if err != nil {
				return itemErr(err)
			}
			if global.JSON {
				out := *vs
				out.Versions = make([]wire.Item, 0, len(vs.Versions))
				for _, v := range vs.Versions {
					out.Versions = append(out.Versions, itemForOutput(v, off))
				}
				return printJSON(cmd, out)
			}
			tw := newTable(cmd)
			fmt.Fprintln(tw, "VERSION\tUPDATED\tBY\tVALUE")
			for _, v := range vs.Versions {
				by := tableCell(v.UpdatedBy, 40)
				if by == "" {
					by = "-"
				}
				t := v.UpdatedAt
				fmt.Fprintf(tw, "%d\t%s\t%s\t%s\n", v.Version, formatTime(&t, "-"), by, tableCell(itemDisplayValue(v, off), 48))
			}
			return tw.Flush()
		},
	}
}

func newSecretsRollbackCmd() *cobra.Command {
	var version int
	cmd := &cobra.Command{
		Use:   "rollback <KEY> --version n",
		Short: "Restore an earlier version (creates a new version)",
		Example: `  ep secret history DB_PASSWORD
  ep secret rollback DB_PASSWORD --version 2`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			key := args[0]
			if version < 1 {
				return errors.New("--version must be 1 or higher (see `ep secret history`)")
			}
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			it, err := s.API.Rollback(s.Workspace, key, version)
			if err != nil {
				return itemErr(err)
			}
			if global.JSON {
				return printJSON(cmd, itemResult(*it))
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Rolled back %q to version %d (now version %d) in workspace %q.\n", key, version, it.Version, s.Workspace)
			return err
		},
	}
	cmd.Flags().IntVar(&version, "version", 0, "version to restore (required)")
	_ = cmd.MarkFlagRequired("version")
	return cmd
}
