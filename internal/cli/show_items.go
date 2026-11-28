package cli

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

func init() { runShowItems = showItems }

// showValueWidth caps the VALUE column; longer values and notes are cut after the first line.
const showValueWidth = 40

// showItems implements `ep show` (SPEC 6): a table of KEY, VALUE, TYPE, TAGS, EXPIRES.
// The list is requested with mask=true unless security is off, so sensitive clear values do
// not reach the CLI at all.
func showItems(cmd *cobra.Command, opts showOptions) error {
	s, err := openSession(cmd)
	if err != nil {
		return err
	}
	off := securityOff()
	list, err := s.API.ListItems(s.Workspace, opts.Tags, opts.Type, opts.Search, !off)
	if err != nil {
		return itemErr(err)
	}
	if global.JSON {
		out := *list
		for i := range out.Items {
			out.Items[i] = itemForOutput(out.Items[i], off)
		}
		return printJSON(cmd, out)
	}
	if len(list.Items) == 0 {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "No items found in workspace %q.\n", s.Workspace)
		return err
	}
	now := time.Now()
	tw := newTable(cmd)
	fmt.Fprintln(tw, "KEY\tVALUE\tTYPE\tTAGS\tEXPIRES")
	for _, it := range list.Items {
		tags := "-"
		if len(it.Tags) > 0 {
			tags = tableCell(strings.Join(it.Tags, ","), 80)
		}
		exp := "-"
		if it.ExpiresAt != nil {
			exp = expiryLabel(*it.ExpiresAt)
		}
		if itemExpired(it, now) {
			if it.ExpiresAt == nil {
				exp = "(expired)"
			} else {
				exp += " (expired)"
			}
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
			tableCell(it.Key, 60), tableCell(itemDisplayValue(it, off), showValueWidth), tableCell(it.Type, 10), tags, exp)
	}
	return tw.Flush()
}
