package cli

import (
	"context"
	"fmt"
	"runtime"
	"time"

	"github.com/kernelv5/envpin/internal/version"
	"github.com/spf13/cobra"
)

func init() { registerShowSub(newShowVersionCmd) }

func clientLine() string {
	return fmt.Sprintf("envpin %s (%s/%s)", version.Version, runtime.GOOS, runtime.GOARCH)
}

func newShowVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Show client and server versions and whether they are compatible",
		Long: `Shows the client version and the server version (from /api/v1/version) and warns when
they are incompatible: the CLI is older than the server's min_cli, or the major versions differ.`,
		Example: `  ep show version`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := loadSession()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			v, verr := s.API.VersionCtx(ctx)
			clientInfo := map[string]string{"version": version.Version, "commit": version.Commit, "os": runtime.GOOS, "arch": runtime.GOARCH}
			if verr != nil {
				verr = friendly(verr)
				if global.JSON {
					_ = printJSON(cmd, map[string]any{"client": clientInfo, "server": nil, "error": verr.Error()})
				} else {
					fmt.Fprintf(out, "Client:  %s\n", clientLine())
				}
				return verr
			}
			ok, reason := version.Compatible(version.Version, v.Server, v.MinCLI)
			if global.JSON {
				if err := printJSON(cmd, map[string]any{
					"client":     clientInfo,
					"server":     map[string]any{"version": v.Server, "api": v.API, "min_cli": v.MinCLI, "url": s.Res.Server},
					"compatible": ok, "reason": reason,
				}); err != nil {
					return err
				}
			} else {
				status := "compatible"
				if !ok {
					status = "INCOMPATIBLE: " + sanitize(reason)
				}
				fmt.Fprintf(out, "Client:  %s\n", clientLine())
				fmt.Fprintf(out, "Server:  envpin %s at %s (api %s)\n", sanitize(v.Server), sanitize(s.Res.Server), sanitize(v.API))
				fmt.Fprintf(out, "Status:  %s\n", status)
			}
			if !ok {
				fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s\n", sanitize(reason))
			}
			return nil
		},
	}
}
