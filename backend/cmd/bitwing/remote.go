package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/bitwingconfig"
	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
)

// remoteLocalCommands run on this machine even when a remote ledger is
// configured: they act on local files, the local daemon, or the launcher
// itself. Everything else is a ledger verb and runs where the ledger is.
var remoteLocalCommands = map[string]bool{
	"init": true, "serve": true, "config": true, "tools": true, "version": true,
	"update": true, "backup": true, "docs": true, "remote": true,
	"profile": true, "switch": true, "completion": true, "help": true,
}

// remoteProbeTimeout bounds one probe of a remote's /version.
const remoteProbeTimeout = 20 * time.Second

func topLevelOf(cmd *cli.Command) *cli.Command {
	if cmd == nil || cmd.Parent() == nil {
		return nil
	}
	for cmd.Parent().Parent() != nil {
		cmd = cmd.Parent()
	}
	return cmd
}

// routesRemotely reports whether cmd is a ledger verb.
func routesRemotely(cmd *cli.Command) bool {
	top := topLevelOf(cmd)
	return top != nil && !remoteLocalCommands[top.Name()]
}

// remoteBypassed reports whether the caller pinned this run to the local file:
// an explicit database path, or BITWING_REMOTE=off.
func remoteBypassed() bool {
	return os.Getenv("BITWING_DB") != "" || os.Getenv("BITWING_REMOTE") == "off"
}

// remoteToken is the credential a profile sends: its own, else the
// environment's, so the token can stay out of the config file.
func remoteToken(r *bitwingconfig.HTTPRemote) string {
	if r != nil && r.Token != "" {
		return r.Token
	}
	return os.Getenv("BITWING_LEDGER_TOKEN")
}

// remoteBuild is what a remote's /version reports about its binary.
type remoteBuild struct {
	VCSRevision string `json:"vcs_revision"`
	Dirty       bool   `json:"dirty"`
}

// probeRemote asks the remote for its build report over the same
// authenticated path ledger operations use, so a passing probe proves the
// URL, the token and the server at once.
func probeRemote(ctx context.Context, r *bitwingconfig.HTTPRemote) (remoteBuild, error) {
	base, err := url.Parse(strings.TrimRight(r.URL, "/"))
	if err != nil || base.Scheme == "" || base.Host == "" {
		return remoteBuild{}, fmt.Errorf("url %q must be http(s)://host[:port]", r.URL)
	}
	ctx, cancel := context.WithTimeout(ctx, remoteProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base.JoinPath("/version").String(), nil)
	if err != nil {
		return remoteBuild{}, err
	}
	if token := remoteToken(r); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return remoteBuild{}, fmt.Errorf("%s: %w", base.Host, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return remoteBuild{}, fmt.Errorf("%s rejected the token; pass the host's token with --token or BITWING_LEDGER_TOKEN", base.Host)
	case resp.StatusCode != http.StatusOK:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return remoteBuild{}, fmt.Errorf("%s answered %s to /version: %s", base.Host, resp.Status, strings.TrimSpace(string(body)))
	}
	var build remoteBuild
	if err := json.NewDecoder(resp.Body).Decode(&build); err != nil {
		return remoteBuild{}, fmt.Errorf("%s returned no build report: %w", base.Host, err)
	}
	return build, nil
}

// remoteHostName names a profile after the host in its URL.
func remoteHostName(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return rawURL
	}
	return u.Hostname()
}

func remoteCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "remote",
		Short: "Use another machine's ledger instead of the local database",
		Long: `A remote makes this machine a client of another machine's bitwing. Ledger
verbs (ticket, finding, group, chore, inbox, brief, info, ...) become one
authenticated HTTP request each to that machine's API, which runs the whole
verb there and answers with the result; this caller's BITWING_AGENT and
BITWING_HOLDER travel with the request. Commands that act on this machine
(tools, serve, backup, config, update, version, docs, init, remote) stay
local, as does chore scheduler. serve start runs the dashboard here against
a loopback proxy that adds the token, and tools git commit resolves its
Tickets and Group trailers on the host.

The host serves its API on an address this machine can reach and requires a
bearer token there; see bitwing docs overview. The token is kept
in the profile, or in BITWING_LEDGER_TOKEN when the profile leaves it out.
BITWING_REMOTE=off or an explicit BITWING_DB runs one command against the
local file instead.

Examples:
  bitwing remote set --url http://desktop:3201 --token <token>
  bitwing remote status
  bitwing remote clear`,
	}
	cmd.AddCommand(remoteSetCmd(), remoteClearCmd(), remoteStatusCmd())
	return cmd
}

// remoteStatus is what status emits.
type remoteStatus struct {
	Profile        string `json:"profile"`
	Configured     bool   `json:"configured"`
	Transport      string `json:"transport,omitempty"`
	URL            string `json:"url,omitempty"`
	Reachable      bool   `json:"reachable"`
	Error          string `json:"error,omitempty"`
	RemoteRevision string `json:"remote_revision,omitempty"`
	LocalRevision  string `json:"local_revision,omitempty"`
	InSync         bool   `json:"in_sync"`
}

// statusFor probes r and fills the report; a failed probe is recorded, not
// returned, so a caller decides whether it matters.
func statusFor(ctx context.Context, profile string, r *bitwingconfig.HTTPRemote) remoteStatus {
	status := remoteStatus{
		Profile: profile, Configured: true, Transport: bitwingconfig.RemoteTransportHTTP, URL: r.URL,
		LocalRevision: buildVersionReport().VCSRevision,
	}
	build, err := probeRemote(ctx, r)
	if err != nil {
		status.Error = err.Error()
		return status
	}
	status.Reachable, status.RemoteRevision = true, build.VCSRevision
	status.InSync = status.RemoteRevision == status.LocalRevision
	return status
}

func remoteSetCmd() *cli.Command {
	var rawURL, token string
	var force bool
	cmd := &cli.Command{
		Use:   "set",
		Short: "Point ledger commands at a machine's API",
		Long: `Point ledger commands at a host after proving it: the host must answer
/version with the token. --force saves an unreachable host anyway, for a
machine that is off right now.

The host is saved as a profile (the one already naming that URL, else one
named after its host) and that profile becomes current; bitwing profile use
selects a saved profile by name.`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if rawURL == "" {
				return fmt.Errorf("--url <http://host:port> is required\n  example: bitwing remote set --url http://desktop:3201 --token <token>")
			}
			if _, err := ledger.NewClient(rawURL, "", ""); err != nil {
				return err
			}
			cfg, err := bitwingconfig.Load()
			if err != nil {
				return err
			}
			name, ok := cfg.ProfileNameForURL(rawURL)
			if !ok {
				name = remoteHostName(rawURL)
			}
			remote := &bitwingconfig.HTTPRemote{URL: rawURL, Token: token}
			status := statusFor(cmd.Context(), name, remote)
			if !status.Reachable && !force {
				return fmt.Errorf("%s did not answer: %s\n  save it anyway with --force", rawURL, status.Error)
			}
			cfg.UpsertHTTPProfile(name, rawURL, token)
			if err := cfg.SetCurrent(name); err != nil {
				return err
			}
			if err := bitwingconfig.Save(cfg); err != nil {
				return err
			}
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), status)
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), rawURL)
			default:
				out := cmd.OutOrStdout()
				if status.Reachable {
					fmt.Fprintf(out, "%s ledger commands now run on %s (profile %s)\n", cli.Green("→"), rawURL, name)
				} else {
					fmt.Fprintf(out, "%s saved %s (profile %s) although it did not answer: %s\n", cli.Yellow("→"), rawURL, name, status.Error)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&rawURL, "url", "", cli.Flag(cli.Required, "The host's API, http(s)://host[:port]", "http://desktop:3201", ""))
	cmd.Flags().StringVar(&token, "token", "", cli.Flag(cli.Optional, "Bearer token the host's API requires; BITWING_LEDGER_TOKEN when omitted", "", ""))
	cmd.Flags().BoolVar(&force, "force", false, cli.Flag(cli.Optional, "Save even when the host does not answer", "", ""))
	return cmd
}

func remoteClearCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "clear",
		Short: "Run ledger commands against the local database again",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			cfg, err := bitwingconfig.Load()
			if err != nil {
				return err
			}
			cleared := cfg.RoutesAway()
			if cleared {
				cfg.Profile = bitwingconfig.LocalProfileName
				if err := bitwingconfig.Save(cfg); err != nil {
					return err
				}
			}
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), struct {
					Cleared bool `json:"cleared"`
				}{cleared})
			case cliout.Plain:
				if cleared {
					fmt.Fprintln(cmd.OutOrStdout(), "cleared")
				} else {
					fmt.Fprintln(cmd.OutOrStdout(), "absent")
				}
			default:
				if cleared {
					fmt.Fprintf(cmd.OutOrStdout(), "%s remote cleared; ledger commands use ~/.bitwing/bitwing.db\n", cli.Green("→"))
				} else {
					fmt.Fprintf(cmd.OutOrStdout(), "%s no remote was configured\n", cli.Yellow("→"))
				}
			}
			return nil
		},
	}
	return cmd
}

func remoteStatusCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "status",
		Short: "Report the configured remote and whether it answers",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			cfg, err := bitwingconfig.Load()
			if err != nil {
				return err
			}
			status := remoteStatus{LocalRevision: buildVersionReport().VCSRevision, Profile: cfg.CurrentProfileName()}
			route, routeErr := cfg.HTTPRoute()
			switch {
			case routeErr != nil:
				status.Configured, status.Error = true, routeErr.Error()
			case route != nil:
				status = statusFor(cmd.Context(), cfg.CurrentProfileName(), route)
			}
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), status)
			case cliout.Plain:
				switch {
				case !status.Configured:
					fmt.Fprintln(cmd.OutOrStdout(), "local")
				case status.Reachable:
					fmt.Fprintln(cmd.OutOrStdout(), "reachable")
				default:
					fmt.Fprintln(cmd.OutOrStdout(), "unreachable")
				}
				return nil
			default:
				out := cmd.OutOrStdout()
				switch {
				case !status.Configured:
					fmt.Fprintf(out, "%s no remote; ledger commands use ~/.bitwing/bitwing.db\n", cli.Green("→"))
				case status.Error != "":
					fmt.Fprintf(out, "%s remote %s (%s) is not answering: %s\n", cli.Red("✗"), status.Profile, status.URL, status.Error)
				case status.InSync:
					fmt.Fprintf(out, "%s remote %s answers at %s; this binary matches\n",
						cli.Green("→"), status.URL, shortRev(status.RemoteRevision))
				default:
					fmt.Fprintf(out, "%s remote %s answers at %s; this binary is at %s; run bitwing update to match\n",
						cli.Yellow("→"), status.URL, shortRev(status.RemoteRevision), shortRev(status.LocalRevision))
				}
				return nil
			}
		},
	}
	return cmd
}
