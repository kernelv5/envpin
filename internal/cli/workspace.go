package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/kernelv5/envpin/internal/client"
	"github.com/spf13/cobra"
)

func init() { register(newWorkspaceCmd) }

func newWorkspaceCmd() *cobra.Command {
	ws := &cobra.Command{
		Use:   "workspace",
		Short: "Show, list, select, create and delete workspaces",
		Long:  "Workspaces group items. One is always selected (default: \"default\"); --workspace overrides it for a single command.",
		Example: `  ep workspace list
  ep workspace select dev
  ep workspace new staging`,
	}
	ws.AddCommand(newWorkspaceShowCmd(), newWorkspaceListCmd(), newWorkspaceSelectCmd(), newWorkspaceNewCmd(), newWorkspaceDeleteCmd())
	return ws
}

func newWorkspaceShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show",
		Short: "Print the selected workspace",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := loadSession()
			if err != nil {
				return err
			}
			if global.JSON {
				return printJSON(cmd, map[string]string{"workspace": s.Workspace})
			}
			fmt.Fprintln(cmd.OutOrStdout(), sanitize(s.Workspace))
			return nil
		},
	}
}

func newWorkspaceListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the workspaces you can see, with item counts (* = selected)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			list, err := s.API.ListWorkspaces()
			if err != nil {
				return friendly(err)
			}
			if global.JSON {
				type entry struct {
					Name      string `json:"name"`
					ItemCount int    `json:"item_count"`
					Access    string `json:"access"`
					Selected  bool   `json:"selected"`
				}
				out := struct {
					Selected   string  `json:"selected"`
					Workspaces []entry `json:"workspaces"`
				}{Selected: s.Workspace, Workspaces: []entry{}}
				for _, w := range list.Workspaces {
					out.Workspaces = append(out.Workspaces, entry{w.Name, w.ItemCount, w.Access, w.Name == s.Workspace})
				}
				return printJSON(cmd, out)
			}
			t := newTable(cmd)
			fmt.Fprintln(t, " \tNAME\tITEMS\tACCESS")
			for _, w := range list.Workspaces {
				mark := " "
				if w.Name == s.Workspace {
					mark = "*"
				}
				fmt.Fprintf(t, "%s\t%s\t%d\t%s\n", mark, sanitize(w.Name), w.ItemCount, sanitize(w.Access))
			}
			return t.Flush()
		},
	}
}

func newWorkspaceSelectCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "select <name>",
		Short:   "Switch the selected workspace (saved in the client config)",
		Example: `  ep workspace select dev`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			list, err := s.API.ListWorkspaces()
			if err != nil {
				return friendly(err)
			}
			found := false
			for _, w := range list.Workspaces {
				if w.Name == name {
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("workspace %q does not exist or is not visible to this token (see `ep workspace list`)", name)
			}
			s.Cfg.Workspace = name
			if err := s.Cfg.Save(); err != nil {
				return err
			}
			if s.Res.WorkspaceFromEnv && s.Res.Workspace != name {
				fmt.Fprintf(cmd.ErrOrStderr(), "Note: ENVPIN_WORKSPACE=%s is set and overrides the selection.\n", sanitize(os.Getenv("ENVPIN_WORKSPACE")))
			}
			if global.JSON {
				return printJSON(cmd, map[string]string{"workspace": name})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Switched to workspace %q.\n", name)
			return nil
		},
	}
}

func newWorkspaceNewCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "new <name>",
		Short:   "Create a workspace (admin)",
		Long:    "Creates a workspace. Names use lowercase letters, digits and '-', up to 64 characters.",
		Example: `  ep workspace new staging`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			w, err := s.API.CreateWorkspace(args[0])
			if err != nil {
				return friendly(err)
			}
			if global.JSON {
				return printJSON(cmd, w)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Created workspace %q.\n", w.Name)
			return nil
		},
	}
}

func newWorkspaceDeleteCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a workspace (admin; not \"default\")",
		Long:  "Deletes a workspace. It must be empty unless --force is given, which deletes its items too.",
		Example: `  ep workspace delete old
  ep workspace delete old --force`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openSession(cmd)
			if err != nil {
				return err
			}
			if err := s.API.DeleteWorkspace(args[0], force); err != nil {
				var ae *client.APIError
				if errors.As(err, &ae) && ae.Status == 409 && !force {
					return errors.New(forceHint(ae.Message))
				}
				return friendly(err)
			}
			if global.JSON {
				return printJSON(cmd, map[string]any{"deleted": args[0]})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Deleted workspace %q.\n", args[0])
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "delete even if the workspace still has items")
	return cmd
}

// forceHint turns the server's "workspace is not empty" message into one message with one
// CLI hint: the server's own "(use force ...)" advice is dropped so the hint is not repeated.
func forceHint(serverMsg string) string {
	msg := sanitize(serverMsg)
	if i := strings.Index(msg, " (use force"); i >= 0 {
		msg = msg[:i]
	}
	return msg + " (use --force to delete it with its items)"
}
