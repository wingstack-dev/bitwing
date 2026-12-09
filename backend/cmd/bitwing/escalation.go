package main

import (
	"fmt"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func escalationCmd() *cli.Command {
	cmd := &cli.Command{
		Use:     "escalation",
		Aliases: []string{"esc"},
		Short:   "Flag a ticket as awaiting a human decision, and clear it when answered",
		Long: `An escalation marks a ticket as waiting on a decision, orthogonal to its
lifecycle status: a ticket can be in_flight and still be awaiting one. An agent
raises one with a question; whoever holds it resolves it with an answer, which
clears the flag and lands on the ticket as a comment. A ticket holds at most one
open escalation at a time.

An escalation carries an audience and a level. The audience is who currently
holds the question and defaults to the owner, so a raise that names none behaves
exactly as it always has. Naming one seats the question with an intermediate
party first, and handoff passes it along with what the last holder tried. The
audience is free-form: bitwing enforces the shape of the ladder, never its
vocabulary, so an external workflow with its own party names uses the same field. The
ticket's turn reads it as the owner or, for anything else, the agent.

The ladder is finite by construction. Past the level bound the audience is
forced to the owner whatever was asked for, and an escalation is never handed to
the audience already holding it.

Examples:
  bitwing ticket escalation raise -i BW-12 -m "ship behind a flag or block on legal?"
  bitwing ticket escalation raise -i BW-12 --audience agent -m "gate refuses an unrelated file"
  bitwing ticket escalation handoff -i BW-12 --to owner -m "retried twice, the gate still refuses"
  bitwing ticket escalation list
  bitwing ticket escalation list -i BW-12
  bitwing ticket escalation resolve -i BW-12 -m "ship behind a flag; legal signed off"`,
	}
	cmd.AddCommand(escalationRaiseCmd(), escalationResolveCmd(), escalationListCmd(), escalationHandoffCmd())
	return cmd
}

func escalationRaiseCmd() *cli.Command {
	var ticketID, msg, audience string
	cmd := &cli.Command{
		Use:   "raise",
		Short: "Flag a ticket as awaiting the human, with a question",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if ticketID == "" {
				return fmt.Errorf("--id / -i is required\n  example: bitwing ticket escalation raise -i BW-12 -m \"...\"")
			}
			msg, err = resolveBodyFlag(cmd, "message", msg, "body-file")
			if err != nil {
				return err
			}
			if msg == "" {
				return fmt.Errorf("--message / -m (or --body-file) is required: the question for the human")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			raised, err := l.RaiseEscalation(cmd.Context(), ledger.RaiseEscalationRequest{
				Ticket: ticketID, Actor: commandActor(cmd), Question: msg, Audience: audience,
			})
			if err != nil {
				return err
			}
			return emitEscalation(cmd, format, raised.Escalation, "raised")
		},
	}
	addAuthorFlag(cmd)
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key", "", ""))
	cmd.Flags().StringVarP(&msg, "message", "m", "", cli.Flag(cli.Required, "The question", "", ""))
	cmd.Flags().StringVar(&audience, "audience", "",
		cli.Flag(cli.Optional, "Who holds the question (free-form)", "", "owner"))
	addBodyFileFlag(cmd, "body-file", "Read the question from a file")
	return cmd
}

func escalationHandoffCmd() *cli.Command {
	var ticketID, msg, to string
	cmd := &cli.Command{
		Use:   "handoff",
		Short: "Pass an open escalation to the next audience, with what was tried",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if ticketID == "" {
				return fmt.Errorf("--id / -i is required\n  example: bitwing ticket escalation handoff -i BW-12 --to owner -m \"...\"")
			}
			if to == "" {
				return fmt.Errorf("--to is required: the audience the question goes to next")
			}
			msg, err = resolveBodyFlag(cmd, "message", msg, "body-file")
			if err != nil {
				return err
			}
			if msg == "" {
				return fmt.Errorf("--message / -m (or --body-file) is required: what you tried, so the next holder does not start over")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			handed, err := l.HandOffEscalation(cmd.Context(), ledger.HandOffEscalationRequest{
				Ticket: ticketID, Actor: commandActor(cmd), To: to, Tried: msg,
			})
			if err != nil {
				return err
			}
			return emitEscalation(cmd, format, handed.Escalation, "handed off")
		},
	}
	addAuthorFlag(cmd)
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key", "", ""))
	cmd.Flags().StringVar(&to, "to", "", cli.Flag(cli.Required, "Audience it goes to next (free-form)", "", ""))
	cmd.Flags().StringVarP(&msg, "message", "m", "", cli.Flag(cli.Required, "What you tried and why it did not close", "", ""))
	addBodyFileFlag(cmd, "body-file", "Read the what-was-tried note from a file")
	return cmd
}

func escalationResolveCmd() *cli.Command {
	var ticketID, msg string
	cmd := &cli.Command{
		Use:   "resolve",
		Short: "Answer a ticket's open escalation, clearing the flag",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if ticketID == "" {
				return fmt.Errorf("--id / -i is required\n  example: bitwing ticket escalation resolve -i BW-12 -m \"...\"")
			}
			msg, err = resolveBodyFlag(cmd, "message", msg, "body-file")
			if err != nil {
				return err
			}
			if msg == "" {
				return fmt.Errorf("--message / -m (or --body-file) is required: the answer")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			resolved, err := l.ResolveEscalation(cmd.Context(), ledger.ResolveEscalationRequest{
				Ticket: ticketID, Actor: commandActor(cmd), Answer: msg,
			})
			if err != nil {
				return err
			}
			return emitEscalation(cmd, format, resolved.Escalation, "resolved")
		},
	}
	addAuthorFlag(cmd)
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key", "", ""))
	cmd.Flags().StringVarP(&msg, "message", "m", "", cli.Flag(cli.Required, "The answer", "", ""))
	addBodyFileFlag(cmd, "body-file", "Read the answer from a file")
	return cmd
}

func escalationListCmd() *cli.Command {
	var ticketID string
	cmd := &cli.Command{
		Use:   "list",
		Short: "List open escalations across the board, or one ticket's escalations with --id",
		Args:  cli.NoArgs,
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
			var escs []work.Escalation
			if ticketID == "" {
				open, err := l.ListOpenEscalations(cmd.Context(), ledger.ListOpenEscalationsRequest{})
				if err != nil {
					return err
				}
				escs = open.Escalations
			} else {
				listed, err := l.ListTicketEscalations(cmd.Context(), ledger.ListTicketEscalationsRequest{Ticket: ticketID})
				if err != nil {
					return err
				}
				escs = listed.Escalations
			}
			switch format {
			case cliout.JSON:
				return cliout.EmitNDJSON(cmd.OutOrStdout(), escs)
			case cliout.Plain:
				for _, e := range escs {
					fmt.Fprintf(cmd.OutOrStdout(), "%d\t%s\t%s\n", e.ID, e.TicketKey, e.Status)
				}
				return nil
			default:
				out := cmd.OutOrStdout()
				if len(escs) == 0 {
					if ticketID == "" {
						fmt.Fprintln(out, "no open escalations; nothing is waiting on the human")
					} else {
						fmt.Fprintf(out, "no escalations on %s\n", ticketID)
					}
					return nil
				}
				for _, e := range escs {
					fmt.Fprintln(out, escalationLine(e))
					if e.Resolution != "" {
						fmt.Fprintf(out, "      %s: %s\n", e.ResolvedBy, e.Resolution)
					}
				}
				return nil
			}
		},
	}
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Optional, "Ticket key; omit to list every open escalation", "", ""))
	return cmd
}

func emitEscalation(cmd *cli.Command, format cliout.Format, esc work.Escalation, verb string) error {
	switch format {
	case cliout.JSON:
		return cliout.EmitJSON(cmd.OutOrStdout(), esc)
	case cliout.Plain:
		fmt.Fprintln(cmd.OutOrStdout(), esc.ID)
		return nil
	default:
		fmt.Fprintf(cmd.OutOrStdout(), "%s %s %s\n", cli.Green("→"), verb, escalationLine(esc))
		return nil
	}
}

func escalationLine(e work.Escalation) string {
	return fmt.Sprintf("#%d %s [%s] %s", e.ID, e.TicketKey, escalationStatusColor(e.Status), e.Question)
}

func escalationStatusColor(status string) string {
	switch status {
	case work.EscalationOpen:
		return cli.Yellow(status)
	case work.EscalationResolved:
		return cli.Green(status)
	default:
		return status
	}
}
