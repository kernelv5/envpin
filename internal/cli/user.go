package cli

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/kernelv5/envpin/internal/wire"
	"github.com/spf13/cobra"
)

func init() { register(newUserCmd) }

func newUserCmd() *cobra.Command {
	u := &cobra.Command{
		Use:   "user",
		Short: "Manage users and their workspace grants (admin)",
		Example: `  ep user add ai-agent
  ep user grant ai-agent ai-agent --read
  ep user list`,
	}
	u.AddCommand(newUserListCmd(), newUserAddCmd(), newUserDeleteCmd(), newUserGrantCmd(), newUserRevokeCmd())
	return u
}

// grantsString renders grants as "dev:read, prod:read-write" (sorted).
func grantsString(g map[string]string, admin bool) string {
	if admin {
		return "all"
	}
	if len(g) == 0 {
		return "-"
	}
	keys := make([]string, 0, len(g))
	for k := range g {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = sanitize(k) + ":" + sanitize(g[k])
	}
	return strings.Join(parts, ", ")
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func newUserListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List users",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			list, err := s.API.ListUsers()
			if err != nil {
				return friendly(err)
			}
			if global.JSON {
				return printJSON(cmd, list)
			}
			t := newTable(cmd)
			fmt.Fprintln(t, "NAME\tROLE\tWEB LOGIN\tGRANTS")
			for _, u := range list.Users {
				fmt.Fprintf(t, "%s\t%s\t%s\t%s\n", sanitize(u.Name), sanitize(u.Role), yesNo(u.HasPassword), grantsString(u.Grants, u.Role == "admin"))
			}
			return t.Flush()
		},
	}
}

func newUserAddCmd() *cobra.Command {
	var admin, withPassword bool
	cmd := &cobra.Command{
		Use:   "add <name>",
		Short: "Create a user",
		Long: `Creates a user. Without --password the user is token-only (for example an AI agent).
With --password you are asked for a web UI password (hidden input).
Give access with ` + "`ep user grant`" + ` and create tokens with ` + "`ep token create`" + `.`,
		Example: `  ep user add ai-agent
  ep user add alice --password`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			req := wire.CreateUser{Name: args[0]}
			if admin {
				req.Role = "admin"
			}
			if withPassword {
				pw, err := promptNewSecret(cmd, "Web UI password")
				if err != nil {
					return err
				}
				if pw == "" {
					return errors.New("empty password")
				}
				req.Password = pw
			}
			u, err := s.API.CreateUser(req)
			if err != nil {
				return friendly(err)
			}
			if global.JSON {
				return printJSON(cmd, u)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Created user %q (%s).\n", u.Name, u.Role)
			return nil
		},
	}
	cmd.Flags().BoolVar(&admin, "admin", false, "give the user the admin role")
	cmd.Flags().BoolVar(&withPassword, "password", false, "prompt for a web UI password")
	return cmd
}

func newUserDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a user and all of their tokens (asks first)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			if !yes {
				ok, err := confirmPrompt(cmd, fmt.Sprintf("Delete user %q and revoke all of their tokens?", args[0]))
				if err != nil {
					return err
				}
				if !ok {
					return errors.New("aborted")
				}
			}
			if err := s.API.DeleteUser(args[0]); err != nil {
				return friendly(err)
			}
			if global.JSON {
				return printJSON(cmd, map[string]any{"deleted": args[0]})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Deleted user %q.\n", args[0])
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

func newUserGrantCmd() *cobra.Command {
	var read, readWrite bool
	cmd := &cobra.Command{
		Use:     "grant <name> <workspace> --read|--read-write",
		Short:   "Let a user read, or read and write, a workspace",
		Example: `  ep user grant ai-agent ai-agent --read`,
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if read == readWrite {
				return errors.New("give exactly one of --read or --read-write")
			}
			access := "read"
			if readWrite {
				access = "read-write"
			}
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			u, err := s.API.Grant(args[0], args[1], access)
			if err != nil {
				return friendly(err)
			}
			if global.JSON {
				return printJSON(cmd, u)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Granted %s on workspace %q to %q.\n", access, args[1], args[0])
			return nil
		},
	}
	cmd.Flags().BoolVar(&read, "read", false, "read-only access")
	cmd.Flags().BoolVar(&readWrite, "read-write", false, "read and write access")
	return cmd
}

func newUserRevokeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "revoke <name> <workspace>",
		Short: "Remove a user's access to a workspace",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			u, err := s.API.Revoke(args[0], args[1])
			if err != nil {
				return friendly(err)
			}
			if global.JSON {
				return printJSON(cmd, u)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Revoked access to workspace %q from %q.\n", args[1], args[0])
			return nil
		},
	}
}
