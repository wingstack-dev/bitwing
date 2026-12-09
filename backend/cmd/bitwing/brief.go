package main

import (
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// --limit 0 lifts the cap.
const briefDefaultLimit = 100

func briefCmd() *cli.Command {
	var f work.ActivityFilter
	var since string
	cmd := &cli.Command{
		Use:   "brief",
		Short: "A high-level briefing of recent ticket activity",
		Long: `A high-level briefing over the activity spine: a scrollable, timestamped,
	high-level read of ticket activity segmented into time windows (last hour,
today, this week, earlier), newest first.

It reads the activity-log spine, so it shows ticket grouping and one-off logged
actions at the right altitude; per-ticket churn stays off it. Use it to get
briefed at a glance without reading raw events or per-ticket comments.

Examples:
  bitwing brief
  bitwing brief --since 24h
  bitwing brief -a agent-birch
  bitwing brief -k group`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if since != "" {
				d, err := time.ParseDuration(since)
				if err != nil {
					return fmt.Errorf("invalid --since %q: want a duration like 10m, 2h, 24h", since)
				}
				t := time.Now().Add(-d)
				f.Since = &t
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			briefed, err := l.Brief(cmd.Context(), ledger.BriefRequest{Filter: f})
			if err != nil {
				return err
			}
			b := briefed.Brief
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), b)
			case cliout.Plain:
				return emitBriefPlain(cmd, b)
			default:
				return emitBriefPretty(cmd, b)
			}
		},
	}
	cmd.Flags().StringVarP(&f.Actor, "actor", "a", "", cli.Flag(cli.Optional, "Filter accomplishments by actor", "", ""))
	cmd.Flags().StringVarP(&f.Kind, "kind", "k", "", cli.Flag(cli.Optional, "Filter accomplishments by kind (activity or lifecycle)", "", ""))
	cmd.Flags().StringVarP(&f.Ticket, "ticket", "i", "", cli.Flag(cli.Optional, "Filter accomplishments to one ticket", "", ""))
	cmd.Flags().StringVarP(&f.Query, "search", "q", "", cli.Flag(cli.Optional, "Plaintext search; -term excludes", "", ""))
	cmd.Flags().StringVar(&since, "since", "", cli.Flag(cli.Optional, "Only accomplishments newer than a duration ago (e.g. 10m, 24h)", "", ""))
	cmd.Flags().IntVar(&f.Limit, "limit", briefDefaultLimit, cli.Flag(cli.Optional, "Cap accomplishments shown; 0 lifts the cap", "", "100"))
	return cmd
}

func emitBriefPretty(cmd *cli.Command, b work.Brief) error {
	out := cmd.OutOrStdout()
	if len(b.Segments) == 0 {
		fmt.Fprintln(out, "no recent activity")
		return nil
	}

	for _, seg := range b.Segments {
		fmt.Fprintf(out, "\n%s\n", cli.Cyan(strings.ToUpper(seg.Label)))
		w := tabwriter.NewWriter(out, 2, 4, 2, ' ', 0)
		for _, e := range seg.Entries {
			fmt.Fprintf(w, "  %s\t%s\t%s\n",
				cli.Dim(e.At.Local().Format("Jan 2 15:04")), e.Actor, activitySummary(e))
		}
		_ = w.Flush()
	}
	return nil
}

func emitBriefPlain(cmd *cli.Command, b work.Brief) error {
	out := cmd.OutOrStdout()
	for _, seg := range b.Segments {
		for _, e := range seg.Entries {
			fmt.Fprintf(out, "%s\t%s\t%s\t%s\n",
				e.At.UTC().Format(time.RFC3339), activityPlainRef(e), e.Actor, activitySummary(e))
		}
	}
	return nil
}
