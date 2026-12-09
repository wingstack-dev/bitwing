package main

import (
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func firstLine(s string) string {
	line := strings.TrimSpace(s)
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	if len(line) > 72 {
		line = line[:69] + "..."
	}
	return line
}

func renderRevisions(cmd *cli.Command, format cliout.Format, revs []work.Revision) error {
	switch format {
	case cliout.JSON:
		for _, revision := range revs {
			if err := cliout.EmitJSON(cmd.OutOrStdout(), map[string]any{"id": revision.ID, "field": revision.Field, "created_at": revision.CreatedAt, "preview": firstLine(revision.Value)}); err != nil {
				return err
			}
		}
		return nil
	case cliout.Plain:
		for _, r := range revs {
			fmt.Fprintln(cmd.OutOrStdout(), r.ID)
		}
		return nil
	default:
		if len(revs) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "no revisions yet; they appear after the first edit")
			return nil
		}
		w := tabwriter.NewWriter(cmd.OutOrStdout(), 2, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tFIELD\tWHEN\tWAS")
		for _, r := range revs {
			fmt.Fprintf(w, "%d\t%s\t%s\t%s\n", r.ID, r.Field, ago(r.CreatedAt), firstLine(r.Value))
		}
		return w.Flush()
	}
}

func ticketHistoryCmd() *cli.Command {
	var ticketID string
	cmd := &cli.Command{
		Use:   "history",
		Short: "List a ticket's prior titles and descriptions, newest first",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if ticketID == "" {
				return fmt.Errorf("--id / -i is required\n  example: bitwing ticket history -i BW-3")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			history, err := l.TicketRevisions(cmd.Context(), ledger.TicketRevisionsRequest{Key: ticketID})
			if err != nil {
				return err
			}
			return renderRevisions(cmd, format, history.Revisions)
		},
	}
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key (e.g. BW-3)", "", ""))
	return cmd
}

func ticketRevertCmd() *cli.Command {
	var ticketID string
	var revision int64
	cmd := &cli.Command{
		Use:   "revert",
		Short: "Restore a ticket field from a revision (see: ticket history)",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if ticketID == "" || revision == 0 {
				return fmt.Errorf("--id and --revision are required\n  example: bitwing ticket revert -i BW-3 --revision 4")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			reverted, err := l.RevertTicket(cmd.Context(), ledger.RevertTicketRequest{
				Key: ticketID, Revision: revision, Actor: commandActor(cmd),
			})
			if err != nil {
				return err
			}
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), reverted.Ticket)
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), reverted.Ticket.Key)
				return nil
			default:
				fmt.Fprintf(cmd.OutOrStdout(), "%s restored %s from revision %d\n", cli.Green("reverted"), reverted.Field, reverted.Revision)
				return nil
			}
		},
	}
	addAuthorFlag(cmd)
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key (e.g. BW-3)", "", ""))
	cmd.Flags().Int64Var(&revision, "revision", 0, cli.Flag(cli.Required, "Revision id from ticket history", "", ""))
	return cmd
}
