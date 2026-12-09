package main

import (
	"fmt"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func deliveryCmd() *cli.Command {
	cmd := &cli.Command{
		Use:     "delivery",
		Aliases: []string{"deliver"},
		Short:   "Record cross-repository delivery facts",
		Long: `A ticket may affect several repositories. Delivery records state what is
owed to another repository and whether that obligation was withdrawn. Git
operations remain the lead agent's responsibility.

Examples:
  bitwing ticket delivery declare -i BW-12 -r sample-config -m "the standards card"
  bitwing ticket delivery drop -i BW-12 -r sample-config -m "committed directly"
  bitwing ticket delivery list -i BW-12`,
	}
	cmd.AddCommand(deliveryDeclareCmd(), deliveryDropCmd(), deliveryListCmd())
	return cmd
}

func deliveryDeclareCmd() *cli.Command {
	var ticketID, repo, note string
	cmd := &cli.Command{
		Use:   "declare",
		Short: "Record that a ticket affects another repository",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			if err := cli.CheckRequired(cmd, "id", "repo"); err != nil {
				return err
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
			declared, err := l.DeclareDelivery(cmd.Context(), ledger.DeclareDeliveryRequest{
				Ticket: ticketID,
				Repo:   repo,
				Actor:  commandActor(cmd),
				Note:   note,
			})
			if err != nil {
				return err
			}
			return emitDelivery(cmd, format, declared.Delivery, "declared")
		},
	}
	addAuthorFlag(cmd)
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key", "", ""))
	cmd.Flags().StringVarP(&repo, "repo", "r", "", cli.Flag(cli.Required, "Repository", "", ""))
	cmd.Flags().StringVarP(&note, "message", "m", "", cli.Flag(cli.Optional, "What that repository is owed", "", ""))
	return cmd
}

func deliveryDropCmd() *cli.Command {
	var ticketID, repo, reason string
	cmd := &cli.Command{
		Use:     "drop",
		Aliases: []string{"withdraw"},
		Short:   "Withdraw a declared delivery with a reason",
		Args:    cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			if err := cli.CheckRequired(cmd, "id", "repo", "message"); err != nil {
				return err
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
			withdrawn, err := l.WithdrawDelivery(cmd.Context(), ledger.WithdrawDeliveryRequest{
				Ticket: ticketID,
				Repo:   repo,
				Reason: reason,
				Actor:  commandActor(cmd),
			})
			if err != nil {
				return err
			}
			return emitDelivery(cmd, format, withdrawn.Delivery, "withdrew")
		},
	}
	addAuthorFlag(cmd)
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key", "", ""))
	cmd.Flags().StringVarP(&repo, "repo", "r", "", cli.Flag(cli.Required, "Repository", "", ""))
	cmd.Flags().StringVarP(&reason, "message", "m", "", cli.Flag(cli.Required, "Why nothing is owed there", "", ""))
	return cmd
}

func deliveryListCmd() *cli.Command {
	var ticketID string
	cmd := &cli.Command{
		Use:   "list",
		Short: "List a ticket's cross-repository deliveries",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			if err := cli.CheckRequired(cmd, "id"); err != nil {
				return err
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
			listed, err := l.ListDeliveries(cmd.Context(), ledger.ListDeliveriesRequest{Ticket: ticketID})
			if err != nil {
				return err
			}
			switch format {
			case cliout.JSON:
				return cliout.EmitNDJSON(cmd.OutOrStdout(), listed.Deliveries)
			case cliout.Plain:
				for _, delivery := range listed.Deliveries {
					fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\n", delivery.Repo, delivery.Status)
				}
			default:
				if len(listed.Deliveries) == 0 {
					fmt.Fprintf(cmd.OutOrStdout(), "%s has no cross-repository deliveries\n", listed.Ticket)
					return nil
				}
				for _, delivery := range listed.Deliveries {
					fmt.Fprintln(cmd.OutOrStdout(), deliveryStatusLine(delivery))
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key", "", ""))
	return cmd
}

func emitDelivery(cmd *cli.Command, format cliout.Format, delivery work.Delivery, verb string) error {
	switch format {
	case cliout.JSON:
		return cliout.EmitJSON(cmd.OutOrStdout(), delivery)
	case cliout.Plain:
		fmt.Fprintln(cmd.OutOrStdout(), delivery.Repo)
	default:
		fmt.Fprintf(cmd.OutOrStdout(), "%s %s %s\n", cli.Green("→"), verb, deliveryStatusLine(delivery))
	}
	return nil
}

func deliveryStatusLine(delivery work.Delivery) string {
	line := work.DeliveryLine(delivery)
	if delivery.Status == work.DeliveryPending {
		return cli.Yellow(line)
	}
	return line
}
