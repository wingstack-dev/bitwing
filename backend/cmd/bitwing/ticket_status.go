package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func ticketStatusCmd() *cli.Command {
	var ticketID, status, authorizedBy, report, summary, reason string
	cmd := &cli.Command{
		Use:   "status",
		Short: "Set a ticket's status (" + strings.Join(work.TicketStatuses, ", ") + ")",
		Long: `Set a ticket's status.

Moving to done with a closing report runs the whole closing sequence from that
one file: in_flight (which pins the matching delivery profiles), the
delivery-decision evidence taken from the report's Decisions section, every
required delivery stage that still blocks completion, the report itself, and
done. The report is the one ` + "`ticket report`" + ` already takes, and it owes every
one of these headings: ` + strings.Join(work.FinishRequiredSections(), ", ") + `.
Answer an empty one with 'none'. Print the template with 'bitwing ticket
report --scaffold'. It is validated before anything is written, so an
incomplete report changes nothing.

Optional stages a profile defines but does not require -- independent review,
release, verification -- are left alone: the close never claims work it did not
witness.

A small, low-stakes ticket closes with --summary instead: one sentence saying
what was done. The short close needs a P2 or P3 ticket that already carries
recorded evidence, such as a landed commit from 'ticket record-landings', and
that owes no required delivery stage. It records the sentence and the evidence
as the closing report. Use the full report for P0 and P1 tickets, for tickets
whose repository contract still requires a stage, and whenever the work left
something undone, a follow-up or a decision a reader should see.

Cancelling owes a reason. --reason records why in the canceller's own words,
and 'ticket show' prints it on the cancelled line, so a backlog sweep leaves a
readable record instead of a status with no story behind it.

When a runner moves an owner ticket on a human's behalf -- a delegated owner
move -- name the authorizing human with --authorized-by. The move's event then
records both who ran it (the runner) and who authorized it, so the log answers
"who authorized this and who ran it" for every owner move.

Examples:
  bitwing ticket status -i BW-3 -s in_flight
  bitwing ticket report --scaffold -o plain > report.md
  bitwing ticket status -i BW-12 -s done --report-file report.md
  bitwing ticket status -i BW-14 -s done --summary "Fixed the typo in the status help."
  bitwing ticket status -i BW-3 -s cancelled --reason "superseded by BW-9"
  bitwing ticket status -i BW-3 -s cancelled --reason "obsolete: the daemon it patched is gone"`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if ticketID == "" {
				return fmt.Errorf("--id / -i is required\n  example: bitwing ticket status -i BW-3 -s in_flight")
			}
			if status == "" {
				return fmt.Errorf("--status / -s is required\n  example: bitwing ticket status -i BW-3 -s in_flight")
			}
			report, err = resolveBodyFlag(cmd, "report", report, "report-file")
			if err != nil {
				return err
			}
			if (cmd.Flags().Changed("report") || cmd.Flags().Changed("report-file")) && strings.TrimSpace(report) == "" {
				return fmt.Errorf("--report / --report-file must contain a closing report")
			}
			if report != "" && status != work.StatusDone {
				return fmt.Errorf("--report / --report-file is the closing report; it only applies to -s done, not %q", status)
			}
			if cmd.Flags().Changed("summary") {
				if status != work.StatusDone {
					return fmt.Errorf("--summary is the short close; it only applies to -s done, not %q", status)
				}
				if report != "" {
					return fmt.Errorf("pass --summary for a short close or --report / --report-file for the full one, not both")
				}
				if strings.TrimSpace(summary) == "" {
					return fmt.Errorf("--summary must say in one sentence what was done")
				}
			}
			reason = strings.TrimSpace(reason)
			if reason != "" && status != work.StatusCancelled {
				return fmt.Errorf("--reason records why a ticket was cancelled; it only applies to -s cancelled, not %q", status)
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			var ticket work.Ticket
			verb := "updated"
			if report != "" || summary != "" {
				closed, err := l.CompleteTicket(cmd.Context(), ledger.CompleteTicketRequest{
					Key: ticketID, Report: report, Summary: summary, Actor: commandActor(cmd),
				})
				if err != nil {
					return err
				}
				for _, step := range closed.Steps {
					fmt.Fprintf(os.Stderr, "%s %s\n", cli.Green("→"), step)
				}
				ticket, verb = closed.Ticket, "completed"
			} else {
				req := ledger.SetTicketStatusRequest{
					Key: ticketID, Status: status, Actor: commandActor(cmd), AuthorizedBy: authorizedBy,
				}
				if reason != "" {
					req.Reason = &reason
				}
				moved, err := l.SetTicketStatus(cmd.Context(), req)
				if err != nil {
					return err
				}
				ticket = moved.Ticket
			}
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), ticket)
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), ticket.Key)
				return nil
			default:
				fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", cli.Green(verb), ticketLine(ticket))
				return nil
			}
		},
	}
	addAuthorFlag(cmd)
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key (e.g. BW-3)", "", ""))
	cmd.Flags().StringVarP(&status, "status", "s", "", cli.Flag(cli.Required, "New status", strings.Join(work.TicketStatuses, ", "), ""))
	cmd.Flags().StringVar(&reason, "reason", "", cli.Flag(cli.Conditional, "Why the ticket was cancelled, with -s cancelled", "", ""))
	cmd.Flags().StringVar(&authorizedBy, "authorized-by", "", cli.Flag(cli.Optional, "Human who authorized a delegated owner move (the runner executes it)", "", ""))
	cmd.Flags().StringVar(&report, "report", "", cli.Flag(cli.Conditional, "Closing report markdown, with -s done", "", ""))
	addBodyFileFlag(cmd, "report-file", "Read the closing report markdown from a file, with -s done")
	cmd.Flags().StringVar(&summary, "summary", "", cli.Flag(cli.Conditional, "One sentence of what was done: the short close for a P2 or P3 ticket with recorded evidence, with -s done", "", ""))
	return cmd
}
