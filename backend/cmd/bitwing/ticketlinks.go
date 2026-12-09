package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func ticketLinkCmd() *cli.Command {
	var ticketID, blocks, relates string
	cmd := &cli.Command{
		Use:   "link",
		Short: "Add a typed link between two tickets",
		Long: `Record a dependency or affinity between two tickets. A blocks link is
directional: the named ticket blocks the target, removing the target from the
actionable queue until its blockers finish. A relates link is symmetric and
carries no behavior; it is for navigation. Self-links and duplicate edges are
rejected.

Examples:
  bitwing ticket link -i BW-5 --blocks BW-3
  bitwing ticket link -i BW-3 --relates BW-12`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			return runLink(cmd, ticketID, blocks, relates, true)
		},
	}
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key the link starts from (e.g. BW-3)", "", ""))
	cmd.Flags().StringVar(&blocks, "blocks", "", cli.Flag(cli.Optional, "Ticket this one blocks (e.g. BW-5)", "", ""))
	cmd.Flags().StringVar(&relates, "relates", "", cli.Flag(cli.Optional, "Ticket this one relates to (e.g. BW-5)", "", ""))
	return cmd
}

func ticketUnlinkCmd() *cli.Command {
	var ticketID, blocks, relates string
	cmd := &cli.Command{
		Use:   "unlink",
		Short: "Remove a typed link between two tickets",
		Long: `Remove a blocks or relates edge previously recorded with bitwing ticket
link. A relates edge is removed from either direction.

Examples:
  bitwing ticket unlink -i BW-5 --blocks BW-3
  bitwing ticket unlink -i BW-3 --relates BW-12`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			return runLink(cmd, ticketID, blocks, relates, false)
		},
	}
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key the link starts from (e.g. BW-3)", "", ""))
	cmd.Flags().StringVar(&blocks, "blocks", "", cli.Flag(cli.Optional, "Linked ticket to unblock (e.g. BW-5)", "", ""))
	cmd.Flags().StringVar(&relates, "relates", "", cli.Flag(cli.Optional, "Related ticket to unlink (e.g. BW-5)", "", ""))
	return cmd
}

func runLink(cmd *cli.Command, ticketID, blocks, relates string, add bool) error {
	format, err := cliout.Resolve(cmd)
	if err != nil {
		return err
	}
	if ticketID == "" {
		return fmt.Errorf("--id / -i is required\n  example: bitwing ticket link -i BW-5 --blocks BW-3")
	}
	linkType, target := work.LinkBlocks, blocks
	switch {
	case blocks != "" && relates != "":
		return fmt.Errorf("pass exactly one of --blocks or --relates, not both")
	case relates != "":
		linkType, target = work.LinkRelates, relates
	case blocks != "":
	default:
		return fmt.Errorf("pass --blocks BW-n or --relates BW-n with the linked ticket")
	}
	l, err := openLedger(cmd.Context())
	if err != nil {
		return err
	}
	defer func() { _ = l.Close() }()

	if add {
		linked, err := l.LinkTickets(cmd.Context(), ledger.LinkTicketsRequest{From: ticketID, To: target, Type: linkType})
		if err != nil {
			return err
		}
		return emitLink(cmd, format, linked.Link, "linked")
	}
	unlinked, err := l.UnlinkTickets(cmd.Context(), ledger.UnlinkTicketsRequest{From: ticketID, To: target, Type: linkType})
	if err != nil {
		return err
	}
	return emitLink(cmd, format,
		work.TicketLink{From: unlinked.From, To: unlinked.To, Type: unlinked.Type}, "unlinked")
}

func emitLink(cmd *cli.Command, format cliout.Format, link work.TicketLink, verb string) error {
	switch format {
	case cliout.JSON:
		if link.CreatedAt.IsZero() {
			return cliout.EmitJSON(cmd.OutOrStdout(), struct {
				From string `json:"from"`
				To   string `json:"to"`
				Type string `json:"type"`
			}{link.From, link.To, link.Type})
		}
		return cliout.EmitJSON(cmd.OutOrStdout(), link)
	case cliout.Plain:
		fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s\n", link.From, link.Type, link.To)
		return nil
	default:
		rel := link.Type
		if link.Type == work.LinkRelates {
			rel = "relates to"
		}
		fmt.Fprintf(cmd.OutOrStdout(), "%s %s %s %s\n", cli.Green("→"), cli.Cyan(link.From), rel+" "+verb+":", cli.Cyan(link.To))
		return nil
	}
}

// printLinks renders one indented line naming the label and every linked
// ticket with its status, and nothing when the set is empty.
func printLinks(out io.Writer, label string, ts []work.Ticket) {
	if len(ts) == 0 {
		return
	}
	parts := make([]string, 0, len(ts))
	for _, t := range ts {
		parts = append(parts, fmt.Sprintf("%s (%s)", t.Key, t.Status))
	}
	fmt.Fprintf(out, "  %s: %s\n", label, strings.Join(parts, ", "))
}
