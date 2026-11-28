package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
)

func init() { register(newShowCmd) }

// showOptions are the filters of `ep show` (SPEC 6).
type showOptions struct {
	Type   string
	Tags   []string
	Search string
}

// runShowItems lists matching items as a table (or JSON). The items task (T10) sets it;
// until then `ep show` reports that it is not implemented.
var runShowItems func(cmd *cobra.Command, opts showOptions) error

// newShowCmd builds `show`: the item table by itself, and the parent of `show version`.
func newShowCmd() *cobra.Command {
	var opts showOptions
	cmd := &cobra.Command{
		Use:   "show",
		Short: "Show items in the workspace (key, masked value, type, tags, expiry)",
		Long: `Lists items of the selected workspace. Sensitive values are masked unless
ENVPIN_SECURITY=off is set for this shell session (see ` + "`ep security off`" + `).
Tags are AND: every --tag must be present on an item.`,
		Example: `  ep show
  ep show --type secret --tag backend
  ep show --search db
  ep show version`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if opts.Type != "" && opts.Type != "secret" && opts.Type != "note" {
				return fmt.Errorf("invalid --type %q: use secret or note", opts.Type)
			}
			if runShowItems == nil {
				return errors.New("`ep show` is not implemented yet")
			}
			return runShowItems(cmd, opts)
		},
	}
	cmd.Flags().StringVar(&opts.Type, "type", "", "only items of this type: secret or note")
	cmd.Flags().StringArrayVar(&opts.Tags, "tag", nil, "only items with this tag (repeatable; all must match)")
	cmd.Flags().StringVar(&opts.Search, "search", "", "match key, tags and description (never values)")
	addShowSubcommands(cmd)
	return cmd
}
