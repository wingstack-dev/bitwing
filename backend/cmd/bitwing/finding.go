package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func findingCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "finding",
		Short: "Finding ledger: fingerprinted observations that reach the board only by promotion",
		Long: `Findings are the one ledger for observations below ticket weight: what audits
report and what a person jots down while working (friction, a security smell,
docs drift). Each carries a stable fingerprint, so re-reporting the same
observation refreshes a finding instead of duplicating it, and a check-run
finding the audit no longer reports is marked resolved -- every run doubles as
a regression check.

There are exactly two exit doors. Promote mints a ticket and links it both
ways; dismiss closes with a durable reason and is never re-litigated. Findings
never become tickets on their own.

For check runs, the surfacing policy decides what earns a ticket: a breach
reported by three consecutive runs, or ten times in total, is promotable;
anything less is a sample and stays in the ledger. One clean run clears it. A
check that could not run reports that instead of a verdict, and records
nothing against its subject.

Examples:
  bitwing finding add -k friction -m "the environment docs never mentioned the dependency cache"
  bitwing finding add -k docs-drift -m "serve page still names the old port" -r bitwing -l docs
  bitwing finding list -k friction --status open
  bitwing finding record --source security-review < findings.json
  bitwing finding list --sustained
  bitwing finding sources
  bitwing finding show --id 7
  bitwing finding promote --id 7
  bitwing finding dismiss --id 8 -m "test fixture, not a real secret"`,
	}
	cmd.AddCommand(findingAddCmd(), findingRecordCmd(), findingListCmd(), findingShowCmd(),
		findingPromoteCmd(), findingDismissCmd(), findingSourcesCmd())
	return cmd
}

func findingAddCmd() *cli.Command {
	var message, kind, severity, source, repo, ticket string
	var labels []string
	cmd := &cli.Command{
		Use:   "add",
		Short: "Record a manual finding: an observation below ticket weight",
		Long: `Add records one observation directly, without a check run: friction, a
security smell, docs drift, a convention gap, a bug too small to file. The
kind is required and open-ended (` + strings.Join(work.KnownFindingKinds, ", ") + `
are the documented ones); labels are free triage vocabulary. The first line of
the message becomes the finding's title, the rest its detail.

The fingerprint is synthesized from the kind, repo, ticket link, and message,
so adding the same observation twice refreshes one ledger row instead of
duplicating it. The entry waits in ` + "`finding list`" + ` until it is promoted
to a ticket or dismissed with a reason.`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if message == "" {
				return fmt.Errorf("--message / -m is required\n  example: bitwing finding add -k friction -m \"what you observed\"")
			}
			if kind == "" {
				return fmt.Errorf("--kind / -k is required, e.g. %s\n  example: bitwing finding add -k friction -m \"what you observed\"", strings.Join(work.KnownFindingKinds, ", "))
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			added, err := l.AddFinding(cmd.Context(), ledger.AddFindingRequest{Finding: work.ManualFinding{
				Kind:     kind,
				Message:  message,
				Severity: severity,
				Source:   source,
				Repo:     repo,
				Ticket:   ticket,
				Actor:    commandActor(cmd),
				Labels:   labels,
			}})
			if err != nil {
				return err
			}
			fnd := added.Finding
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), fnd)
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), fnd.ID)
				return nil
			default:
				fmt.Fprintf(cmd.OutOrStdout(), "%s recorded finding #%d [%s] %s\n",
					cli.Green("→"), fnd.ID, fnd.Kind, fnd.Title)
				return nil
			}
		},
	}
	addAuthorFlag(cmd)
	cmd.Flags().StringVarP(&message, "message", "m", "", cli.Flag(cli.Required, "The observation (first line becomes the title)", "", ""))
	cmd.Flags().StringVarP(&kind, "kind", "k", "", cli.Flag(cli.Required, "Kind of observation (open set)", strings.Join(work.KnownFindingKinds, ", ")+", ...", ""))
	cmd.Flags().StringArrayVarP(&labels, "label", "l", nil, cli.Flag(cli.Optional, "Triage label (repeatable)", "", ""))
	cmd.Flags().StringVar(&severity, "severity", "", cli.Flag(cli.Optional, "Severity", strings.Join(work.Severities, ", "), work.SeverityMedium))
	cmd.Flags().StringVar(&source, "source", "", cli.Flag(cli.Optional, "Where the observation came from (work, review, chore run)", "", work.FindingSourceManual))
	cmd.Flags().StringVarP(&ticket, "ticket", "i", "", cli.Flag(cli.Optional, "Ticket this observation arose under", "", ""))
	cmd.Flags().StringVarP(&repo, "repo", "r", "", cli.Flag(cli.Optional, "Repository the observation is about", "", ""))
	return cmd
}

func findingRecordCmd() *cli.Command {
	var source, file, couldNotRun string
	cmd := &cli.Command{
		Use:   "record",
		Short: "Apply one check run: upsert reported findings, resolve absent ones",
		Long: `Record a source's findings as a single run. Reads a JSON array of findings from
stdin (or --file): each is {fingerprint, severity, title, detail}. A new
fingerprint is inserted open; an existing one refreshes; a previously resolved
one reopens as a regression; and any still-open finding of this source that the
run did not report is marked resolved.

A check that could not run says so with --could-not-run instead of reporting an
empty result. That distinction is the whole point: an empty report means "I
looked and everything is fine", which resolves every open finding of the source.
A check whose harness never started has looked at nothing, so it resolves
nothing -- and once it has failed to start for three consecutive attempts the
ledger raises a finding against the check itself.`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if source == "" {
				return fmt.Errorf("--source is required\n  example: bitwing finding record --source security-review < findings.json")
			}
			report := work.RunReport{Source: source}
			if couldNotRun != "" {
				if file != "" {
					return fmt.Errorf("--could-not-run and --file contradict each other: a check that never ran has no findings to read")
				}
				report.Outcome = work.CheckCouldNotRun
				report.Reason = couldNotRun
			} else {
				raw, err := readInput(cmd, file)
				if err != nil {
					return err
				}
				if err := json.Unmarshal(raw, &report.Findings); err != nil {
					return fmt.Errorf("parse findings JSON: %w\n  expected an array of {fingerprint, severity, title, detail}", err)
				}
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			recorded, err := l.RecordCheckRun(cmd.Context(), ledger.RecordCheckRunRequest{Report: report})
			if err != nil {
				return err
			}
			res := recorded.Result
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), res)
			case cliout.Plain:
				fmt.Fprintf(cmd.OutOrStdout(), "%s\t%d\t%d\t%d\t%d\t%d\t%d\n",
					res.Outcome, res.Seen, res.New, res.Updated, res.Reopened, res.Resolved, res.Sustained)
				return nil
			default:
				out := cmd.OutOrStdout()
				if res.Outcome == work.CheckCouldNotRun {
					fmt.Fprintf(out, "%s %s could not run: %s\n", cli.Yellow("→"), res.Source, couldNotRun)
					fmt.Fprintln(out, "  nothing was resolved; the ledger keeps what the last completed run found")
					if res.New+res.Reopened > 0 {
						fmt.Fprintf(out, "  raised %s: a check this blind is a defect of its own\n",
							work.HarnessFingerprint(res.Source))
					}
				} else {
					fmt.Fprintf(out,
						"%s %s: %d seen (%d new, %d updated, %d reopened, %d resolved)\n",
						cli.Green("→"), res.Source, res.Seen, res.New, res.Updated, res.Reopened, res.Resolved)
				}
				if res.Sustained > 0 {
					fmt.Fprintf(out, "  %d sustained; promote with: bitwing finding list --sustained\n", res.Sustained)
				}
				return nil
			}
		},
	}
	cmd.Flags().StringVar(&source, "source", "", cli.Flag(cli.Required, "The audit that produced these findings", "", ""))
	cmd.Flags().StringVarP(&file, "file", "f", "", cli.Flag(cli.Optional, "Read findings JSON from a file", "", "stdin"))
	cmd.Flags().StringVar(&couldNotRun, "could-not-run", "", cli.Flag(cli.Optional, "Record that the check never ran, and why", "", ""))
	return cmd
}

func findingSourcesCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "sources",
		Short: "Show every check's last run, so one that stopped running is visible",
		Long: `Sources is the dashboard tier of the surfacing policy: current state for every
check that has ever recorded a run, demanding nothing. It answers the question a
per-finding view cannot -- whether a check is still running at all. A check with
a clean ledger and a could-not-run streak is not healthy, it is blind.`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			listed, err := l.ListCheckSources(cmd.Context(), ledger.ListCheckSourcesRequest{})
			if err != nil {
				return err
			}
			sources := listed.Sources
			switch format {
			case cliout.JSON:
				return cliout.EmitNDJSON(cmd.OutOrStdout(), sources)
			case cliout.Plain:
				for _, c := range sources {
					fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%d\t%d\n", c.Source, c.Outcome, c.Runs, c.BlindRuns)
				}
				return nil
			default:
				out := cmd.OutOrStdout()
				if len(sources) == 0 {
					fmt.Fprintln(out, "no check has recorded a run yet")
					return nil
				}
				for _, c := range sources {
					fmt.Fprintf(out, "%-24s %s  last run %s, %d open\n",
						c.Source, checkOutcomeColor(c.Outcome), ago(c.LastRunAt), c.OpenIssues)
					if c.BlindRuns > 0 {
						fmt.Fprintf(out, "  blind for %d consecutive run%s: %s\n",
							c.BlindRuns, plural(c.BlindRuns), c.Reason)
					}
				}
				return nil
			}
		},
	}
	return cmd
}

// defaultFindingListLimit bounds the listing because the ledger holds enough
// findings that an unbounded read is a megabyte, and a reader who wants all of
// them says so with --limit 0.
const defaultFindingListLimit = 50

// truncatedFindingsNotice is the human lane's signal; the JSON lane carries a
// trailing summary record instead, so a pipe never loses it.
const truncatedFindingsNotice = "more than %d findings match; narrow with --severity, --repo, --kind or --search, or pass --limit 0\n"

func findingListCmd() *cli.Command {
	var f work.FindingFilter
	cmd := &cli.Command{
		Use:   "list",
		Short: "List findings, most severe first (resolved and wont_fix hidden unless --all)",
		Long: `List findings, most severe first. Resolved and wont_fix findings are hidden
unless --all.

The listing is bounded to ` + strconv.Itoa(defaultFindingListLimit) + ` findings. A JSON listing ends with a
{"kind":"summary"} record carrying returned, limit and truncated; the human
lanes say so on stderr instead. Narrow with --severity, --repo, --kind or
--search, or pass --limit 0 to read every match.

Examples:
  bitwing finding list --severity critical
  bitwing finding list --repo bitwing --limit 10
  bitwing finding list --limit 0 -o json`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			if f.Limit < 0 {
				return fmt.Errorf("--limit must be zero or greater")
			}
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			listed, err := l.ListFindings(cmd.Context(), ledger.ListFindingsRequest{Filter: f})
			if err != nil {
				return err
			}
			findings, truncated := listed.Findings, listed.Truncated
			switch format {
			case cliout.JSON:
				for _, finding := range findings {
					if err := cliout.EmitJSON(cmd.OutOrStdout(), map[string]any{"id": finding.ID, "severity": finding.Severity, "status": finding.Status, "kind": finding.Kind, "title": finding.Title, "promotable": finding.Promotable()}); err != nil {
						return err
					}
				}
				if len(findings) == 0 {
					return nil
				}
				// safety: a reader capturing only stdout would otherwise take a
				// truncated listing for the whole ledger.
				return json.NewEncoder(cmd.OutOrStdout()).Encode(struct {
					Kind      string `json:"kind"`
					Returned  int    `json:"returned"`
					Limit     int    `json:"limit"`
					Truncated bool   `json:"truncated"`
				}{"summary", len(findings), f.Limit, truncated})
			case cliout.Plain:
				for _, fnd := range findings {
					fmt.Fprintf(cmd.OutOrStdout(), "%d\t%s\t%s\n", fnd.ID, fnd.Severity, fnd.Status)
				}
				if truncated {
					fmt.Fprintf(cmd.ErrOrStderr(), truncatedFindingsNotice, f.Limit)
				}
				return nil
			default:
				out := cmd.OutOrStdout()
				if len(findings) == 0 {
					fmt.Fprintln(out, "no findings match; the ledger is clear")
					return nil
				}
				for _, fnd := range findings {
					fmt.Fprintln(out, findingLine(fnd))
				}
				if truncated {
					fmt.Fprintf(cmd.ErrOrStderr(), truncatedFindingsNotice, f.Limit)
				}
				return nil
			}
		},
	}
	cmd.Flags().StringVar(&f.Source, "source", "", cli.Flag(cli.Optional, "Filter by source (comma-separated)", "", ""))
	cmd.Flags().StringVarP(&f.Kind, "kind", "k", "", cli.Flag(cli.Optional, "Filter by kind (comma-separated)", strings.Join(work.KnownFindingKinds, ", ")+", ...", ""))
	cmd.Flags().StringVarP(&f.Label, "label", "l", "", cli.Flag(cli.Optional, "Filter by label (comma-separated)", "", ""))
	cmd.Flags().StringVarP(&f.Repo, "repo", "r", "", cli.Flag(cli.Optional, "Filter by repository (comma-separated)", "", ""))
	cmd.Flags().StringVarP(&f.Ticket, "ticket", "i", "", cli.Flag(cli.Optional, "Filter by linked ticket", "", ""))
	cmd.Flags().StringVarP(&f.Query, "search", "q", "", cli.Flag(cli.Optional, "Search finding text", "", ""))
	cmd.Flags().StringVar(&f.Severity, "severity", "", cli.Flag(cli.Optional, "Filter by severity (comma-separated)", strings.Join(work.Severities, ", "), ""))
	cmd.Flags().StringVar(&f.Status, "status", "", cli.Flag(cli.Optional, "Filter by status (comma-separated)", strings.Join(work.FindingStatuses, ", "), "open + promoted"))
	cmd.Flags().BoolVar(&f.All, "all", false, cli.Flag(cli.Optional, "Include resolved and wont_fix findings", "", ""))
	cmd.Flags().BoolVar(&f.Sustained, "sustained", false, cli.Flag(cli.Optional, "Only findings that have earned a ticket", "", ""))
	cmd.Flags().IntVar(&f.Limit, "limit", defaultFindingListLimit,
		cli.Flag(cli.Optional, "Maximum findings to return (0 is unbounded)", "", strconv.Itoa(defaultFindingListLimit)))
	return cmd
}

func findingShowCmd() *cli.Command {
	var id int64
	cmd := &cli.Command{
		Use:   "show",
		Short: "Show one finding with its full detail and linked ticket",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if id == 0 {
				return fmt.Errorf("--id is required\n  example: bitwing finding show --id 7")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			shown, err := l.ShowFinding(cmd.Context(), ledger.ShowFindingRequest{ID: id})
			if err != nil {
				return err
			}
			fnd := shown.Finding
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), fnd)
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), fnd.Fingerprint)
				return nil
			default:
				out := cmd.OutOrStdout()
				fmt.Fprintln(out, findingLine(fnd))
				fmt.Fprintf(out, "  source: %s   fingerprint: %s\n", fnd.Source, fnd.Fingerprint)
				if fnd.Kind != "" {
					fmt.Fprintf(out, "  kind: %s\n", fnd.Kind)
				}
				if len(fnd.Labels) > 0 {
					fmt.Fprintf(out, "  labels: %s\n", strings.Join(fnd.Labels, ", "))
				}
				if fnd.Repo != "" {
					fmt.Fprintf(out, "  repo: %s\n", fnd.Repo)
				}
				if fnd.LinkedTicket != "" {
					fmt.Fprintf(out, "  arose under %s\n", fnd.LinkedTicket)
				}
				fmt.Fprintf(out, "  first seen %s, last seen %s\n", ago(fnd.FirstSeen), ago(fnd.LastSeen))
				fmt.Fprintf(out, "  sustain %d/%d consecutive runs, budget %d/%d breaches -- %s\n",
					fnd.Streak, work.SustainRuns, fnd.Breaches, work.BreachBudget, promotableWord(fnd))
				if fnd.TicketKey != "" {
					fmt.Fprintf(out, "  promoted to %s\n", fnd.TicketKey)
				}
				if fnd.DismissReason != "" {
					fmt.Fprintf(out, "  dismissed: %s\n", fnd.DismissReason)
				}
				if fnd.Detail != "" {
					fmt.Fprintf(out, "\n%s\n", fnd.Detail)
				}
				return nil
			}
		},
	}
	cmd.Flags().Int64Var(&id, "id", 0, cli.Flag(cli.Required, "Finding id (from finding list)", "", ""))
	return cmd
}

func findingPromoteCmd() *cli.Command {
	var id int64
	var priority, repo string
	var force bool
	cmd := &cli.Command{
		Use:   "promote",
		Short: "Mint a ticket from a sustained finding and mark it promoted",
		Long: `Promote turns one open finding into a tracked ticket and links them. The
ticket's title and body come from the finding; its priority defaults from the
finding's severity (critical/high -> P1, medium -> P2, low -> P3) and -p
overrides. This is the only door from the ledger to the board.

A finding has to have earned it: reported by three consecutive runs of its
check, or ten times in total. A single bad sample is refused, which is what
keeps the board free of the flakes that get boards ignored. --force overrides
for a human who has looked and decided it cannot wait.`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if id == 0 {
				return fmt.Errorf("--id is required\n  example: bitwing finding promote --id 7")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			promoted, err := l.PromoteFinding(cmd.Context(), ledger.PromoteFindingRequest{
				ID: id, Priority: priority, Repo: repo, Force: force,
			})
			if err != nil {
				return err
			}
			fnd, t := promoted.Finding, promoted.Ticket
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), promoted)
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), t.Key)
				return nil
			default:
				fmt.Fprintf(cmd.OutOrStdout(), "%s promoted finding %d to %s [%s] %s\n",
					cli.Green("→"), fnd.ID, t.Key, t.Priority, t.Title)
				return nil
			}
		},
	}
	cmd.Flags().Int64Var(&id, "id", 0, cli.Flag(cli.Required, "Finding id (from finding list)", "", ""))
	cmd.Flags().StringVarP(&priority, "priority", "p", "", cli.Flag(cli.Optional, "Ticket priority (overrides severity mapping)", "P0, P1, P2, P3", "from severity"))
	cmd.Flags().StringVarP(&repo, "repo", "r", "", cli.Flag(cli.Optional, "Repository the ticket references", "", ""))
	cmd.Flags().BoolVar(&force, "force", false, cli.Flag(cli.Optional, "File a finding that has not sustained yet", "", ""))
	return cmd
}

func findingDismissCmd() *cli.Command {
	var id int64
	var msg string
	cmd := &cli.Command{
		Use:   "dismiss",
		Short: "Mark a finding wont_fix with a durable reason (never re-litigated)",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if id == 0 {
				return fmt.Errorf("--id is required\n  example: bitwing finding dismiss --id 8 -m \"reason\"")
			}
			if msg == "" {
				return fmt.Errorf("--message / -m is required: why this finding is wont_fix")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			dismissed, err := l.DismissFinding(cmd.Context(), ledger.DismissFindingRequest{ID: id, Reason: msg})
			if err != nil {
				return err
			}
			fnd := dismissed.Finding
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), fnd)
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), fnd.ID)
				return nil
			default:
				fmt.Fprintf(cmd.OutOrStdout(), "%s dismissed finding %d: %s\n", cli.Green("→"), fnd.ID, msg)
				return nil
			}
		},
	}
	cmd.Flags().Int64Var(&id, "id", 0, cli.Flag(cli.Required, "Finding id (from finding list)", "", ""))
	cmd.Flags().StringVarP(&msg, "message", "m", "", cli.Flag(cli.Required, "Reason for dismissing", "", ""))
	return cmd
}

func readInput(cmd *cli.Command, file string) ([]byte, error) {
	if file != "" {
		return os.ReadFile(file)
	}
	return io.ReadAll(cmd.InOrStdin())
}

func findingLine(f work.Finding) string {
	line := fmt.Sprintf("#%d [%s] %s", f.ID, findingSeverityColor(f.Severity), findingStatusColor(f.Status))
	if f.Kind != "" {
		line += " (" + f.Kind + ")"
	}
	line += " " + f.Title
	if f.Status == work.FindingOpen && f.Promotable() {
		line += " " + cli.Yellow("(sustained)")
	}
	return line
}

func promotableWord(f work.Finding) string {
	if f.Promotable() {
		return "has earned a ticket"
	}
	return "stays in the ledger"
}

// checkOutcomeColor reads a could-not-run as amber rather than red: a check that
// never started is a different state from one that ran and found something.
func checkOutcomeColor(outcome string) string {
	switch outcome {
	case work.CheckPassed:
		return cli.Green(outcome)
	case work.CheckCouldNotRun:
		return cli.Yellow(outcome)
	default:
		return cli.Red(outcome)
	}
}

func findingSeverityColor(sev string) string {
	switch sev {
	case work.SeverityCritical, work.SeverityHigh:
		return cli.Red(sev)
	case work.SeverityMedium:
		return cli.Yellow(sev)
	default:
		return cli.Cyan(sev)
	}
}

func findingStatusColor(status string) string {
	switch status {
	case work.FindingOpen:
		return cli.Red(status)
	case work.FindingPromoted:
		return cli.Yellow(status)
	default:
		return cli.Green(status)
	}
}
