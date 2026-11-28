package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/wire"
	"github.com/spf13/cobra"
)

func init() { register(newTokenCmd) }

func newTokenCmd() *cobra.Command {
	t := &cobra.Command{
		Use:   "token",
		Short: "Create, list and revoke access tokens",
		Long:  "Tokens authenticate the CLI, scripts and AI agents. Each belongs to a user and can be narrowed to some workspaces, read-only or run-only, with an expiry.",
	}
	t.AddCommand(newTokenCreateCmd(), newTokenListCmd(), newTokenRevokeCmd())
	return t
}

const tokenShownOnce = "Copy this token now: it is shown only once and cannot be retrieved later."

func newTokenCreateCmd() *cobra.Command {
	var (
		user, ttl, label  string
		workspaces        []string
		readOnly, runOnly bool
	)
	cmd := &cobra.Command{
		Use:   "create --user <name> [--workspace w]... [--read-only] [--run-only] [--ttl 24h] [--label l]",
		Short: "Create a token (shown once)",
		Long: `Creates a token for a user. The token is printed once and cannot be shown again.

--workspace (repeatable) narrows the token to those workspaces. --read-only forbids writes.
--run-only lets the token use ` + "`ep run`" + ` but never read values. --ttl sets an expiry such as 24h
("0" = no expiry; leave it out for the server default).`,
		Example: `  # a short-lived run-only token for an AI agent (give it to the agent as ENVPIN_TOKEN)
  ep token create --user ai-agent --workspace ai-agent --run-only --ttl 24h --label "claude-code laptop"

  # a read-only token for a script
  ep token create --user alice --workspace dev --read-only --label ci`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if ttl != "" {
				d, err := config.ParseDuration(ttl)
				if err != nil {
					return err
				}
				if d < 0 {
					return fmt.Errorf("invalid --ttl %q: must not be negative", ttl)
				}
			}
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			ct, err := s.API.CreateToken(wire.CreateToken{
				User: user, Workspaces: workspaces, ReadOnly: readOnly, RunOnly: runOnly, TTL: ttl, Label: label,
			})
			if err != nil {
				return friendly(err)
			}
			if global.JSON {
				return printJSON(cmd, struct {
					wire.CreatedToken
					Warning string `json:"warning"`
				}{*ct, tokenShownOnce})
			}
			w := cmd.OutOrStdout()
			fmt.Fprintf(w, "Created token %s for user %q.\n\n", sanitize(ct.ID), ct.User)
			fmt.Fprintf(w, "  %s\n\n", ct.Plain)
			fmt.Fprintf(w, "%s\n", tokenShownOnce)
			return nil
		},
	}
	cmd.Flags().StringVar(&user, "user", "", "user the token belongs to (default: you)")
	cmd.Flags().StringArrayVarP(&workspaces, "workspace", "w", nil, "limit the token to this workspace (repeatable)")
	cmd.Flags().BoolVar(&readOnly, "read-only", false, "token cannot write")
	cmd.Flags().BoolVar(&runOnly, "run-only", false, "token can run commands with secrets but never read values")
	cmd.Flags().StringVar(&ttl, "ttl", "", `lifetime, e.g. 24h ("0" = no expiry; default: server setting)`)
	cmd.Flags().StringVar(&label, "label", "", "a name for the token, shown in lists and the audit log")
	return cmd
}

func tokenFlags(t wire.Token) string {
	var f []string
	if t.ReadOnly {
		f = append(f, "read-only")
	}
	if t.RunOnly {
		f = append(f, "run-only")
	}
	if len(f) == 0 {
		return "-"
	}
	return strings.Join(f, ",")
}

func newTokenListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List tokens (never the token values)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			list, err := s.API.ListTokens()
			if err != nil {
				return friendly(err)
			}
			if global.JSON {
				return printJSON(cmd, list)
			}
			t := newTable(cmd)
			fmt.Fprintln(t, "ID\tUSER\tLABEL\tWORKSPACES\tFLAGS\tEXPIRES\tLAST USED")
			for _, tk := range list.Tokens {
				wsList := "all"
				if len(tk.Workspaces) > 0 {
					wsList = sanitize(strings.Join(tk.Workspaces, ","))
				}
				label := sanitize(tk.Label)
				if label == "" {
					label = "-"
				}
				fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", sanitize(tk.ID), sanitize(tk.User), label, wsList, tokenFlags(tk),
					formatTime(tk.ExpiresAt, "never"), formatTime(tk.LastUsedAt, "never"))
			}
			return t.Flush()
		},
	}
}

func newTokenRevokeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "revoke <id>",
		Short: "Revoke a token (takes effect on its next request)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(args[0]) == "" {
				return errors.New("token id is empty")
			}
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			if err := s.API.RevokeToken(args[0]); err != nil {
				return friendly(err)
			}
			if global.JSON {
				return printJSON(cmd, map[string]any{"revoked": args[0]})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Revoked token %s.\n", sanitize(args[0]))
			return nil
		},
	}
}
