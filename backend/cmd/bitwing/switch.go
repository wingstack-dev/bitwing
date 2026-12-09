package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/backup"
	"github.com/wingstack-dev/bitwing/backend/internal/bitwingconfig"
	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/env"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// switchStep runs one bitwing verb as the user would type it, so every step
// of a switch is the verb it names with that verb's own checks and output.
// The steps run this same build, never an older one on PATH, because they
// must know the verbs this build planned. A test points it at a recorder.
var switchStep = func(ctx context.Context, out io.Writer, args ...string) error {
	self, err := os.Executable()
	if err != nil {
		self, err = env.BitwingBinary()
		if err != nil {
			return fmt.Errorf("locate own binary: %w", err)
		}
	}
	c := exec.CommandContext(ctx, self, args...)
	c.Stdout = out
	c.Stderr = out
	return c.Run()
}

type switchReport struct {
	Profile string   `json:"profile"`
	Role    string   `json:"role"`
	URL     string   `json:"url,omitempty"`
	Steps   []string `json:"steps"`
	// Unchanged marks a switch to the profile already in use, which runs no step.
	Unchanged bool `json:"unchanged,omitempty"`
}

func switchCmd() *cli.Command {
	var profile string
	var force, keepLocal bool
	cmd := &cli.Command{
		Use:   "switch",
		Short: "Move the ledger to a profile: hand it to another machine or take it here",
		Long: `Switch performs the whole ledger handoff through the offsite snapshot.

A remote profile hands the ledger away: the local server stops, the ledger is
marked released, a snapshot is taken and uploaded (with the latest.db alias),
and ledger commands are routed to that host. When this machine is already a client, only the routing changes,
because the ledger is not here to snapshot.

The local profile takes the ledger: any server or proxy stops, the newest
offsite snapshot is pulled and installed, routing is cleared, and the local
server starts. Pull refuses a snapshot another machine still holds, and
refuses to discard newer local work, unless --force, which also releases a
hold another machine left and saves an unreachable host on a handoff. A pull that fails leaves the
routing as it was, so the switch can simply be run again.

Switching to the profile already in use runs nothing and exits 0. Local
counts as in use only once this machine's ledger holds work, so a fresh
machine, or one with only an empty ledger, always pulls.

Run the handoff on the machine giving the ledger up before taking it on
another one, so the snapshot holds its last writes.

Examples:
  bitwing switch --profile desktop
  bitwing switch --profile local
  bitwing profile list`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if profile == "" {
				return fmt.Errorf("--profile <name> is required; see: bitwing profile list")
			}
			cfg, err := bitwingconfig.Load()
			if err != nil {
				return err
			}
			p, err := cfg.LookupProfile(profile)
			if err != nil {
				return err
			}
			report, err := runSwitch(cmd.Context(), cmd.ErrOrStderr(), cfg, profile, p, switchOptions{force: force, keepLocal: keepLocal})
			if err != nil {
				return err
			}
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), report)
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), report.Role)
			default:
				out := cmd.OutOrStdout()
				if report.Unchanged {
					fmt.Fprintf(out, "%s already on profile %s; nothing to do\n", cli.Yellow("→"), report.Profile)
				} else if report.Role == "owner" {
					fmt.Fprintf(out, "%s this machine owns the ledger; ledger commands use ~/.bitwing/bitwing.db\n", cli.Green("→"))
				} else {
					fmt.Fprintf(out, "%s ledger commands now run on %s; bitwing serve start opens its dashboard here\n", cli.Green("→"), report.URL)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&profile, "profile", "", cli.Flag(cli.Required, "Profile to switch to", "local, desktop", ""))
	cmd.Flags().BoolVar(&force, "force", false, cli.Flag(cli.Optional, "Discard newer local work on pull, take a held ledger, or save an unreachable host", "", ""))
	cmd.Flags().BoolVar(&keepLocal, "keep-local", false, cli.Flag(cli.Optional, "Keep a newer local ledger instead of pulling, when nobody else holds it", "", ""))
	return cmd
}

type switchOptions struct {
	force, keepLocal bool
}

// runSwitch checks the configuration before the first step and orders the
// steps so a failure leaves the machine recoverable by rerunning the switch:
// a pull runs before routing is cleared, and a handoff proves the host last,
// so the worst case is a stopped local server with routing unchanged. Step
// progress goes to progress, never stdout, which carries only the result.
func runSwitch(ctx context.Context, progress io.Writer, cfg bitwingconfig.Config, name string, p bitwingconfig.Profile, opts switchOptions) (switchReport, error) {
	force := opts.force
	report := switchReport{Profile: name, Steps: []string{}}
	if switchActive(ctx, cfg, name, p) {
		report.Unchanged = true
		if p.Local() {
			report.Role = "owner"
		} else {
			report.Role, report.URL = "client", p.HTTP.URL
		}
		return report, nil
	}
	var steps [][]string
	if p.Local() {
		if cfg.Backup.DownloadCommand == "" {
			return report, fmt.Errorf("taking the ledger needs backup.download_command; set it with:\n" +
				"  bitwing config set --backup-download-command \"aws s3 cp s3://my-bucket/bitwing/latest.db {}\"")
		}
		report.Role = "owner"
		pull := []string{"backup", "pull"}
		if force {
			pull = append(pull, "--force")
		}
		if opts.keepLocal {
			pull = append(pull, "--keep-local")
		}
		steps = [][]string{{"serve", "stop"}, pull, {"profile", "use", bitwingconfig.LocalProfileName}, {"serve", "start"}}
	} else {
		report.Role = "client"
		report.URL = p.HTTP.URL
		set := []string{"profile", "use", name}
		if force {
			set = append(set, "--force")
		}
		if !holdsLedgerHere(ctx) {
			// safety: the dashboard proxy points at the old host, so it stops too.
			steps = [][]string{{"serve", "stop"}, set}
		} else {
			if cfg.Backup.UploadCommand == "" {
				return report, fmt.Errorf("handing the ledger off needs backup.upload_command so the other machine can pull it; set it with:\n" +
					"  bitwing config set --backup-upload-command \"aws s3 cp {} s3://my-bucket/bitwing/\"")
			}
			run := []string{"backup", "run", "--release"}
			if force {
				run = append(run, "--force")
			}
			// safety: routing moves before the release snapshot, so no ledger
			// verb on this machine can write after the snapshot is taken.
			steps = [][]string{{"serve", "stop"}, set, run}
		}
	}
	for _, step := range steps {
		line := "bitwing " + strings.Join(step, " ")
		fmt.Fprintf(progress, "%s %s\n", cli.Cyan("$"), line)
		if err := switchStep(ctx, progress, step...); err != nil {
			return report, fmt.Errorf("%s failed: %w\n  finish the switch by hand from that step", line, err)
		}
		report.Steps = append(report.Steps, line)
	}
	return report, nil
}

// profileActive reports whether name is the profile in use.
func profileActive(cfg bitwingconfig.Config, name string) bool {
	return cfg.CurrentProfileName() == name
}

// holdsLedgerHere reports whether this machine's ledger is its own to hand
// off: held here, or never marked while routing is local.
func holdsLedgerHere(ctx context.Context) bool {
	path := work.DBPath()
	if _, err := os.Stat(path); err != nil {
		return false
	}
	hold, err := backup.ReadHold(ctx, path)
	if err != nil {
		return false
	}
	if hold.State == "" {
		cfg, err := bitwingconfig.Load()
		return err == nil && !cfg.RoutesAway()
	}
	return hold.HeldBy(backup.HostName())
}

// switchActive is profileActive with one more condition for local: routing
// that points nowhere is not the same as holding the ledger. A ledger with
// no authored work does not count either, because any ledger verb creates an
// empty file, and a machine holding only that must still pull.
func switchActive(ctx context.Context, cfg bitwingconfig.Config, name string, p bitwingconfig.Profile) bool {
	if !profileActive(cfg, name) {
		return false
	}
	if !p.Local() {
		return true
	}
	activity, err := backup.LatestActivity(ctx, work.DBPath())
	return err == nil && activity.Found
}

func profileCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "profile",
		Short: "Name the machines the ledger can live on, for bitwing switch",
		Long: `A profile names one machine the ledger can live on. "local" is this machine
and always exists. An http profile names the API ledger commands go to while
it is current, in the same form remote set takes: the host's URL and the
bearer token it requires. The current profile is the first line of
~/.bitwing/config.yaml; profile use changes it, and profile list marks it.

Examples:
  bitwing profile set --name desktop --url http://desktop.example.ts.net:3201 --token <token>
  bitwing profile set --name laptop --url http://desktop.example.ts.net:3201 --token <token>
  bitwing profile use desktop
  bitwing profile list
  bitwing profile rm --name laptop`,
	}
	cmd.AddCommand(profileSetCmd(), profileUseCmd(), profileListCmd(), profileRmCmd())
	return cmd
}

func profileSetCmd() *cli.Command {
	var name, rawURL, token string
	cmd := &cli.Command{
		Use:   "set",
		Short: "Define or replace an http profile",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if name == "" || rawURL == "" {
				return fmt.Errorf("--name and --url are required\n  example: bitwing profile set --name desktop --url http://desktop.example.ts.net:3201 --token <token>")
			}
			if name == bitwingconfig.LocalProfileName {
				return fmt.Errorf("%q is this machine and cannot point at a remote", name)
			}
			if _, err := ledger.NewClient(rawURL, "", ""); err != nil {
				return err
			}
			cfg, err := bitwingconfig.Load()
			if err != nil {
				return err
			}
			if cfg.Profiles == nil {
				cfg.Profiles = map[string]bitwingconfig.Profile{}
			}
			p := bitwingconfig.Profile{
				Transport: bitwingconfig.RemoteTransportHTTP,
				HTTP:      &bitwingconfig.HTTPRemote{URL: rawURL, Token: token},
			}
			cfg.Profiles[name] = p
			if err := bitwingconfig.Save(cfg); err != nil {
				return err
			}
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), profileRow{Name: name, Transport: p.Transport, URL: rawURL})
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), name)
			default:
				fmt.Fprintf(cmd.OutOrStdout(), "%s profile %s: http %s\n", cli.Green("→"), name, rawURL)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", cli.Flag(cli.Required, "Profile name", "desktop", ""))
	cmd.Flags().StringVar(&rawURL, "url", "", cli.Flag(cli.Required, "The machine's API, http(s)://host[:port]", "http://desktop:3201", ""))
	cmd.Flags().StringVar(&token, "token", "", cli.Flag(cli.Optional, "Bearer token that API requires; BITWING_LEDGER_TOKEN when omitted", "", ""))
	return cmd
}

func profileUseCmd() *cli.Command {
	var force bool
	cmd := &cli.Command{
		Use:   "use <name>",
		Short: "Make a profile current: route ledger commands to it, or back to this machine",
		Long: `Select the profile ledger commands follow. A remote profile is proved first:
its host must answer "bitwing version"; --force selects it anyway for a
machine that is off right now. "local" runs ledger commands against this
machine's own ledger again.`,
		Args: cli.ExactArgs(1),
		RunE: func(cmd *cli.Command, args []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			cfg, err := bitwingconfig.Load()
			if err != nil {
				return err
			}
			status, err := useProfile(cmd.Context(), &cfg, args[0], force)
			if err != nil {
				return err
			}
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), status)
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), status.Profile)
			default:
				out := cmd.OutOrStdout()
				if !status.Configured {
					fmt.Fprintf(out, "%s profile local; ledger commands use ~/.bitwing/bitwing.db\n", cli.Green("→"))
					return nil
				}
				fmt.Fprintf(out, "%s profile %s; ledger commands now run on %s\n", cli.Green("→"), status.Profile, status.URL)
				if !status.Reachable {
					fmt.Fprintf(out, "%s selected without proof: %s\n", cli.Yellow("!"), status.Error)
				} else if !status.InSync {
					fmt.Fprintf(out, "  remote at %s, this binary at %s; run bitwing update to match\n",
						shortRev(status.RemoteRevision), shortRev(status.LocalRevision))
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, cli.Flag(cli.Optional, "Select a remote profile whose host does not answer", "", ""))
	return cmd
}

// useProfile proves a remote profile's API, then makes the profile current and
// saves the config.
func useProfile(ctx context.Context, cfg *bitwingconfig.Config, name string, force bool) (remoteStatus, error) {
	p, err := cfg.LookupProfile(name)
	if err != nil {
		return remoteStatus{}, err
	}
	status := remoteStatus{Profile: name, LocalRevision: buildVersionReport().VCSRevision}
	if !p.Local() {
		status = statusFor(ctx, name, p.HTTP)
		if !status.Reachable && !force {
			return remoteStatus{}, fmt.Errorf("%s did not answer: %s\n  select it anyway with --force", p.HTTP.URL, status.Error)
		}
	}
	if err := cfg.SetCurrent(name); err != nil {
		return remoteStatus{}, err
	}
	if err := bitwingconfig.Save(*cfg); err != nil {
		return remoteStatus{}, err
	}
	return status, nil
}

type profileRow struct {
	Name      string `json:"name"`
	Transport string `json:"transport"`
	URL       string `json:"url,omitempty"`
	// Error says why a stored profile cannot be used, empty when it can.
	Error string `json:"error,omitempty"`
	// Active marks the profile whose routing this machine uses now.
	Active bool `json:"active"`
}

func profileListCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "list",
		Short: "List profiles and mark the one in use",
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
			rows := profileRows(cfg)
			switch format {
			case cliout.JSON:
				return cliout.EmitNDJSON(cmd.OutOrStdout(), rows)
			case cliout.Plain:
				for _, r := range rows {
					fmt.Fprintln(cmd.OutOrStdout(), r.Name)
				}
			default:
				out := cmd.OutOrStdout()
				for _, r := range rows {
					mark := " "
					if r.Active {
						mark = cli.Green("*")
					}
					switch {
					case r.Error != "":
						fmt.Fprintf(out, "%s %-12s %s (invalid: %s)\n", mark, r.Name, r.Transport, r.Error)
					case r.Transport == bitwingconfig.ProfileTransportLocal:
						fmt.Fprintf(out, "%s %-12s this machine\n", mark, r.Name)
					default:
						fmt.Fprintf(out, "%s %-12s http %s\n", mark, r.Name, r.URL)
					}
				}
			}
			return nil
		},
	}
	return cmd
}

// profileRows marks active by comparing routing, not by remembering the last
// switch, so a remote set by hand still shows the truth.
func profileRows(cfg bitwingconfig.Config) []profileRow {
	names := cfg.ProfileNames()
	rows := make([]profileRow, 0, len(names))
	for _, name := range names {
		p, err := cfg.LookupProfile(name)
		if err != nil {
			rows = append(rows, profileRow{Name: name, Transport: cfg.Profiles[name].Transport, Active: profileActive(cfg, name), Error: err.Error()})
			continue
		}
		row := profileRow{Name: name, Transport: p.Transport, Active: profileActive(cfg, name)}
		if !p.Local() {
			row.URL = p.HTTP.URL
		}
		rows = append(rows, row)
	}
	return rows
}

func profileRmCmd() *cli.Command {
	var name string
	cmd := &cli.Command{
		Use:   "rm",
		Short: "Remove a profile",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if name == "" {
				return fmt.Errorf("--name is required")
			}
			cfg, err := bitwingconfig.Load()
			if err != nil {
				return err
			}
			_, present := cfg.Profiles[name]
			if present {
				delete(cfg.Profiles, name)
				if err := bitwingconfig.Save(cfg); err != nil {
					return err
				}
			}
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), struct {
					Removed bool `json:"removed"`
				}{present})
			case cliout.Plain:
				if present {
					fmt.Fprintln(cmd.OutOrStdout(), "removed")
				} else {
					fmt.Fprintln(cmd.OutOrStdout(), "absent")
				}
			default:
				if present {
					fmt.Fprintf(cmd.OutOrStdout(), "%s removed profile %s\n", cli.Green("→"), name)
				} else {
					fmt.Fprintf(cmd.OutOrStdout(), "%s no profile named %s\n", cli.Yellow("→"), name)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", cli.Flag(cli.Required, "Profile name", "laptop", ""))
	return cmd
}
