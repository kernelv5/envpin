package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/kernelv5/envpin/internal/client"
	"github.com/kernelv5/envpin/internal/config"
	"github.com/kernelv5/envpin/internal/version"
	"github.com/kernelv5/envpin/internal/wire"
	"github.com/spf13/cobra"
)

func init() {
	register(newConfigureCmd)
	register(newLoginCmd)
	register(newLogoutCmd)
	register(newPingCmd)
	register(newStatusCmd)
}

// ---- configure ----

const defaultPort = 7700

func newConfigureCmd() *cobra.Command {
	var (
		host    string
		port    int
		scheme  string
		yes     bool
		trustFP string
	)
	cmd := &cobra.Command{
		Use:   "configure",
		Short: "Connect to a server: set its address and log in",
		Long: `Set where the ep server is. Asks for host (default 127.0.0.1) and port (default 7700),
then detects the scheme: HTTPS if the server offers it, otherwise HTTP.

If the server uses a self-signed certificate, its SHA-256 fingerprint is shown and you are
asked whether to trust it; the fingerprint is then pinned in the client config, and later
connections are accepted only if the certificate matches.

A pinned certificate is never replaced automatically: if the client config holds a pinned
fingerprint and the server presents a different certificate (even at another address),
--yes and piped input are refused. Re-trust it interactively (type the word yes) or pass
--trust-fingerprint <sha256-hex> with the new fingerprint, checked on the server first.

Then it logs you in: it asks for your access token (hidden input), checks it with the server
and stores it. A stored token that the server still accepts is kept and you are not asked.
Press Enter at the token prompt to skip; 'ep login' does this step on its own later.

With --yes nothing is asked: the defaults are used and the login step is skipped. With --json
the login step is skipped too.
Your selected workspace is kept.`,
		Example: `  ep configure
  ep configure --host 10.0.0.5 --port 7700 --yes
  ep configure --host 127.0.0.1 --scheme http
  ep configure --host 10.0.0.5 --trust-fingerprint 3f1c...e9a0   # re-trust a changed certificate`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.LoadClient()
			if err != nil {
				return err
			}
			defHost, defPort := "127.0.0.1", defaultPort
			if u, err := url.Parse(cfg.Server); err == nil && u.Hostname() != "" {
				defHost = u.Hostname()
				if p, err := strconv.Atoi(u.Port()); err == nil {
					defPort = p
				}
			}
			fl := cmd.Flags()
			if !fl.Changed("host") {
				host = defHost
				if !yes {
					if host, err = promptLine(cmd, "Server host", defHost); err != nil {
						return err
					}
				}
			}
			if !fl.Changed("port") {
				port = defPort
				if !yes {
					ps, err := promptLine(cmd, "Server port", strconv.Itoa(defPort))
					if err != nil {
						return err
					}
					if port, err = strconv.Atoi(ps); err != nil {
						return fmt.Errorf("invalid port %q", ps)
					}
				}
			}
			host = strings.Trim(strings.TrimSpace(host), "[]")
			if host == "" || strings.ContainsAny(host, "/ \t") || strings.Contains(host, "://") {
				return fmt.Errorf("invalid host %q: give a name or IP address, not a URL", host)
			}
			if port < 1 || port > 65535 {
				return fmt.Errorf("invalid port %d", port)
			}
			scheme = strings.ToLower(scheme)
			if scheme != "auto" && scheme != "http" && scheme != "https" {
				return fmt.Errorf("invalid scheme %q: use auto, http or https", scheme)
			}
			trustFP = client.NormalizeFingerprint(trustFP)
			if trustFP != "" && !client.ValidFingerprint(trustFP) {
				return errors.New("invalid --trust-fingerprint: expected the 64 hex characters of a SHA-256 fingerprint")
			}
			errOut := cmd.ErrOrStderr()

			var (
				newURL, newPin, srvVer string
			)
			addr := net.JoinHostPort(host, strconv.Itoa(port))
			known := client.NormalizeFingerprint(cfg.TLSFingerprint)
			warnPlain := func() {
				if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
					fmt.Fprintln(errOut, "Warning: plain HTTP to a non-loopback address sends your token unencrypted.")
				}
			}
			if scheme == "http" {
				newURL = "http://" + addr
				warnPlain()
				if known != "" {
					fmt.Fprintf(errOut, "Warning: this removes the TLS certificate you pinned for %s.\n", serverLabel(cfg.Server))
				}
			} else {
				res, err := client.Probe(host, port, scheme, cfg.TLSFingerprint)
				if err != nil {
					if client.IsUnreachable(err) {
						return fmt.Errorf("cannot reach a server at %s: check it with `ep server status` (use --scheme http to save the address without checking)", addr)
					}
					return err
				}
				newURL, srvVer = res.URL, res.Version.Server
				if res.Scheme == "http" {
					// A pinned TLS server that now answers only plain HTTP is either a
					// deliberate change or a downgrade attack: never accept it automatically.
					// The same applies when the saved server already used HTTPS (CA-trusted, no pin).
					wasTLS := strings.HasPrefix(strings.ToLower(strings.TrimSpace(cfg.Server)), "https://")
					if known != "" || wasTLS {
						return fmt.Errorf("the server at %s answered over plain HTTP, but you previously used TLS for %s: refusing to downgrade automatically. "+
							"If this is intended, run `ep configure --host %s --port %d --scheme http`. Nothing was changed",
							sanitize(addr), serverLabel(cfg.Server), sanitize(host), port)
					}
					warnPlain()
				}
				if res.Scheme == "https" && !res.Trusted {
					// Any pin already in the config must match, whatever the URL is spelled like.
					if known == "" || known != res.Fingerprint {
						if err := trustCertificate(cmd, addr, res.Fingerprint, known, cfg.Server, yes, trustFP); err != nil {
							return err
						}
					}
					newPin = res.Fingerprint
				}
			}

			cfg.Server = newURL
			cfg.TLSFingerprint = newPin
			if err := cfg.Save(); err != nil {
				return err
			}
			if os.Getenv("ENVPIN_SERVER") != "" {
				fmt.Fprintln(errOut, "Note: ENVPIN_SERVER is set and overrides the saved address.")
			}
			if global.JSON {
				return printJSON(cmd, map[string]any{
					"server":          newURL,
					"tls_fingerprint": newPin,
					"server_version":  srvVer,
					"config":          cfg.Path,
				})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Server set to %s\n", newURL)
			if newPin != "" {
				fmt.Fprintln(cmd.OutOrStdout(), "Certificate fingerprint pinned.")
			}
			if yes {
				if cfg.Token == "" {
					fmt.Fprintln(cmd.OutOrStdout(), "Next: run `ep login`.")
				}
				return nil
			}
			return loginAfterConfigure(cmd, cfg)
		},
	}
	cmd.Flags().StringVar(&host, "host", "", "server host (default 127.0.0.1)")
	cmd.Flags().IntVar(&port, "port", 0, "server port (default 7700)")
	cmd.Flags().StringVar(&scheme, "scheme", "auto", "auto | http | https")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "ask nothing: use defaults, skip the login step and trust a NEW self-signed certificate (never replaces a pinned one)")
	cmd.Flags().StringVar(&trustFP, "trust-fingerprint", "", "trust the server certificate with this SHA-256 fingerprint (required to replace a pinned certificate non-interactively)")
	return cmd
}

// errTokenRejected means the server answered and refused the token.
var errTokenRejected = errors.New("token rejected")

// verifyAndStoreToken checks tok against the server in res and, when the server accepts it,
// stores it in the client config. A refused token returns errTokenRejected and saves nothing.
func verifyAndStoreToken(cfg *config.Client, res config.Resolved, tok string) (*wire.Ping, error) {
	res.Token = tok
	api, err := client.New(res)
	if err != nil {
		return nil, err
	}
	api.Token = tok
	p, err := api.Ping()
	if err != nil {
		var ae *client.APIError
		if errors.As(err, &ae) && ae.Status == 401 {
			return nil, errTokenRejected
		}
		return nil, friendly(err)
	}
	cfg.Token = tok
	if err := cfg.Save(); err != nil {
		return nil, err
	}
	return p, nil
}

func printLoggedIn(out io.Writer, p *wire.Ping, server string) {
	fmt.Fprintf(out, "Logged in as %s (%s) on %s.\n", sanitize(p.User), sanitize(p.Role), sanitize(server))
	switch {
	case p.RunOnly:
		fmt.Fprintln(out, "This is a run-only token: it can run commands with secrets but never reads values.")
	case p.ReadOnly:
		fmt.Fprintln(out, "This is a read-only token.")
	}
}

// loginAfterConfigure is the second half of `ep configure`: it makes sure a token the server
// accepts is stored. It never fails the command for a skipped or missing token, because the
// address is already saved; only a token that was given and refused is an error.
func loginAfterConfigure(cmd *cobra.Command, cfg *config.Client) error {
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	const later = "Next: run `ep login`."
	res := cfg.Resolve()
	if res.ServerFromEnv && client.CanonicalURL(res.Server) != client.CanonicalURL(cfg.Server) {
		// A token must be checked against the saved server, which is not the one in use.
		fmt.Fprintln(out, later)
		return nil
	}
	if res.Token != "" {
		api, err := client.New(res)
		if err != nil {
			return err
		}
		p, err := api.Ping()
		var ae *client.APIError
		switch {
		case err == nil:
			fmt.Fprintf(out, "Already logged in as %s (%s).\n", sanitize(p.User), sanitize(p.Role))
			return nil
		case errors.As(err, &ae) && ae.Status == 401:
			if res.TokenFromEnv {
				fmt.Fprintln(errOut, "The token in ENVPIN_TOKEN is not valid for this server. Unset it, then run `ep login`.")
				return nil
			}
			fmt.Fprintln(errOut, "The saved token is not valid for this server.")
		default:
			fmt.Fprintf(errOut, "Could not check the saved token: %v\n", friendly(err))
			fmt.Fprintln(out, later)
			return nil
		}
	}

	_, isTTY := inputFile(cmd)
	fmt.Fprintln(errOut, "Log in: paste your access token (epk_...). `ep server install` printed the admin token.")
	fmt.Fprintln(errOut, "The input is hidden. Press Enter to skip.")
	for attempt := 1; ; attempt++ {
		tok, err := promptSecret(cmd, "Token")
		if err != nil {
			var none *noInputError
			if errors.As(err, &none) {
				fmt.Fprintln(out, later)
				return nil
			}
			return err
		}
		if tok = strings.TrimSpace(tok); tok == "" {
			fmt.Fprintln(out, later)
			return nil
		}
		p, err := verifyAndStoreToken(cfg, res, tok)
		if err == nil {
			printLoggedIn(out, p, res.Server)
			return nil
		}
		if !errors.Is(err, errTokenRejected) {
			return err
		}
		if !isTTY || attempt == 3 {
			return errors.New("the server rejected this token (invalid, revoked or expired). The server address was saved; run `ep login` to try again")
		}
		fmt.Fprintln(errOut, "The server rejected this token. Try again, or press Enter to skip.")
	}
}

// ---- login / logout ----

func newLoginCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "login",
		Short: "Store an access token (from ENVPIN_TOKEN or a hidden prompt)",
		Long: `Reads a token from ENVPIN_TOKEN or a hidden prompt, verifies it with the server and
stores it in the client config (owner-only file). The token is never printed.`,
		Example: `  ep login
  ENVPIN_TOKEN=epk_... ep login`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := loadSession()
			if err != nil {
				return err
			}
			// The token is stored in the config file, so it must be verified against the server
			// that file points at, not against an ENVPIN_SERVER override.
			saved := strings.TrimSpace(s.Cfg.Server)
			if saved == "" {
				saved = config.DefaultServerURL
			}
			if s.Res.ServerFromEnv && client.CanonicalURL(s.Res.Server) != client.CanonicalURL(saved) {
				return fmt.Errorf("ENVPIN_SERVER points to %s but the config is for %s: run `ep configure` first, or unset ENVPIN_SERVER",
					sanitize(s.Res.Server), sanitize(saved))
			}
			tok := strings.TrimSpace(s.Res.Token)
			if !s.Res.TokenFromEnv {
				if tok, err = promptSecret(cmd, "Token"); err != nil {
					return err
				}
				tok = strings.TrimSpace(tok)
			}
			if tok == "" {
				return errors.New("no token given")
			}
			p, err := verifyAndStoreToken(s.Cfg, s.Res, tok)
			if err != nil {
				if errors.Is(err, errTokenRejected) {
					return errors.New("the server rejected this token (invalid, revoked or expired); nothing was saved")
				}
				return err
			}
			if global.JSON {
				return printJSON(cmd, map[string]any{
					"logged_in": true, "user": p.User, "role": p.Role, "token_label": p.TokenLabel,
					"read_only": p.ReadOnly, "run_only": p.RunOnly, "server": s.Res.Server,
				})
			}
			printLoggedIn(cmd.OutOrStdout(), p, s.Res.Server)
			return nil
		},
	}
}

func newLogoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "logout",
		Short:   "Remove the stored token",
		Example: `  ep logout`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := loadSession()
			if err != nil {
				return err
			}
			had := s.Cfg.Token != ""
			s.Cfg.Token = ""
			if err := s.Cfg.Save(); err != nil {
				return err
			}
			if s.Res.TokenFromEnv {
				fmt.Fprintln(cmd.ErrOrStderr(), "Note: ENVPIN_TOKEN is set in this environment and still applies; unset it to log out fully.")
			}
			if global.JSON {
				return printJSON(cmd, map[string]any{"logged_out": true, "had_token": had})
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Logged out.")
			return nil
		},
	}
}

// ---- ping ----

func newPingCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "ping",
		Short: "Check the server and whether your token is valid",
		Long: `Makes one round trip to the server. Prints status, server address, response time and
whether the token is valid. Exits 1 if the server is unreachable.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := loadSession()
			if err != nil {
				return err
			}
			start := time.Now()
			token, user := "none", ""
			var callErr error
			if s.Res.Token == "" {
				_, callErr = s.API.Health()
			} else {
				pr, perr := s.API.Ping()
				callErr = perr
				if perr == nil {
					token, user = "valid", pr.User
				}
			}
			ms := float64(time.Since(start).Microseconds()) / 1000
			status := "ok"
			var ae *client.APIError
			isAPI := errors.As(callErr, &ae)
			if isAPI && ae.Status == 401 && s.Res.Token != "" {
				// The server answered: it is reachable, the token is not valid.
				token, status, callErr = "invalid", "unauthorized", nil
			}
			if callErr != nil {
				switch {
				case isAPI && ae.Status == 429:
					status = "rate_limited"
				case isAPI:
					status = "error"
				default:
					status = "unreachable"
				}
				if global.JSON {
					_ = printJSON(cmd, map[string]any{"status": status, "server": s.Res.Server, "token_valid": false, "error": friendly(callErr).Error()})
				}
				return friendly(callErr)
			}
			if global.JSON {
				out := map[string]any{"status": status, "server": s.Res.Server, "response_ms": ms, "token": token, "token_valid": token == "valid"}
				if user != "" {
					out["user"] = user
				}
				return printJSON(cmd, out)
			}
			w := cmd.OutOrStdout()
			fmt.Fprintf(w, "status: %s\n", status)
			fmt.Fprintf(w, "server: %s\n", sanitize(s.Res.Server))
			fmt.Fprintf(w, "response time: %.1f ms\n", ms)
			switch token {
			case "valid":
				fmt.Fprintf(w, "token valid: yes (user %s)\n", sanitize(user))
			case "invalid":
				fmt.Fprintln(w, "token valid: no (run `ep login`)")
			default:
				fmt.Fprintln(w, "token valid: no token (run `ep login`)")
			}
			return nil
		},
	}
}

// ---- status ----

func newStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show server, user, workspace, masking and versions",
		Example: `  ep status
  ep status --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := loadSession()
			if err != nil {
				return err
			}
			user, role := "", ""
			userNote := "not logged in"
			serverVer := ""
			reachable := false
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			v, verr := s.API.VersionCtx(ctx)
			cancel()
			var compatible any = nil // unknown until the server answers
			reason := "server unreachable"
			if verr == nil {
				reachable, serverVer = true, v.Server
				ok, why := version.Compatible(version.Version, v.Server, v.MinCLI)
				compatible, reason = ok, why
				if !ok {
					fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s\n", sanitize(why))
				}
				if s.Res.Token != "" {
					p, perr := s.API.Ping()
					switch {
					case perr == nil:
						user, role, userNote = p.User, p.Role, ""
					default:
						userNote = "token invalid or expired"
						var ae *client.APIError
						if !errors.As(perr, &ae) || ae.Status != 401 {
							userNote = "unknown (" + sanitize(perr.Error()) + ")"
						}
					}
				}
			} else if s.Res.Token != "" {
				userNote = "unknown (server unreachable)"
			}
			sec := "on"
			if securityOff() {
				sec = "off"
			}
			if global.JSON {
				return printJSON(cmd, map[string]any{
					"server": s.Res.Server, "server_reachable": reachable, "logged_in": user != "",
					"user": user, "role": role, "workspace": s.Workspace, "security": sec,
					"cli_version": version.Version, "server_version": serverVer,
					"compatible": compatible, "reason": reason,
				})
			}
			var who string
			if user != "" {
				who = fmt.Sprintf("%s (%s)", sanitize(user), sanitize(role))
			} else {
				who = userNote
			}
			sv := sanitize(serverVer)
			if sv == "" {
				sv = "unknown (server unreachable)"
			}
			w := newTable(cmd)
			fmt.Fprintf(w, "Server:\t%s\n", sanitize(s.Res.Server))
			fmt.Fprintf(w, "User:\t%s\n", who)
			fmt.Fprintf(w, "Workspace:\t%s\n", sanitize(s.Workspace))
			fmt.Fprintf(w, "Security:\t%s\n", sec)
			fmt.Fprintf(w, "CLI version:\t%s\n", version.Version)
			fmt.Fprintf(w, "Server version:\t%s\n", sv)
			return w.Flush()
		},
	}
}

// serverLabel names a previously configured server in messages (sanitized; never blank).
func serverLabel(s string) string {
	if strings.TrimSpace(s) == "" {
		return "your previous server"
	}
	return sanitize(s)
}

// trustCertificate decides whether to pin a self-signed certificate. A first-time pin may be
// confirmed with y, --yes or --trust-fingerprint. Replacing an already pinned fingerprint
// (changed certificate) is never automatic: it needs --trust-fingerprint equal to the
// presented fingerprint, or a terminal where the user types the word "yes".
func trustCertificate(cmd *cobra.Command, addr, presented, known, oldServer string, yes bool, trustFP string) error {
	changed := known != ""
	errOut := cmd.ErrOrStderr()
	fmt.Fprintf(errOut, "The server at %s presented a certificate that is not signed by a trusted authority.\n", sanitize(addr))
	if changed {
		fmt.Fprintf(errOut, "WARNING: this replaces the certificate you trusted for %s. It can mean the server certificate was replaced, you are switching to a different server, or someone is intercepting the connection.\n", serverLabel(oldServer))
		fmt.Fprintf(errOut, "Pinned fingerprint:    %s\n", known)
	}
	fmt.Fprintf(errOut, "SHA-256 fingerprint:   %s\n", presented)

	if trustFP != "" {
		if trustFP != presented {
			return fmt.Errorf("--trust-fingerprint %s does not match the fingerprint the server presented (%s); nothing was changed", trustFP, presented)
		}
		return nil
	}
	if !changed {
		if yes {
			return nil
		}
		ok, err := confirmPrompt(cmd, "Trust this certificate?")
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("certificate not trusted; configuration not changed")
		}
		return nil
	}
	mismatch := fmt.Errorf("the certificate presented by %s (%s) differs from the one you trusted for %s (%s): this replaces the pinned certificate, refusing to trust it automatically. "+
		"If you expect this change, verify the new fingerprint on the server, then re-run `ep configure` interactively and type yes, "+
		"or pass --trust-fingerprint %s. Nothing was changed", sanitize(addr), presented, serverLabel(oldServer), known, presented)
	if yes || !stdinIsTTY(cmd) {
		return mismatch
	}
	ans, err := promptLine(cmd, "Type the word yes to trust the NEW certificate", "")
	if err != nil {
		return err
	}
	if strings.TrimSpace(ans) != "yes" {
		return errors.New("certificate not trusted; configuration not changed")
	}
	return nil
}
