package main

import (
	"fmt"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func extCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "ext",
		Short: "Hang a consumer's own facts on a ticket, in a namespace bitwing never reads",
		Long: `A ticket is driven by something -- an external harness, a local script, a Codex
run -- and that something needs to record which run drove it, which lane handled
it, and where to click to watch it. Every time that came up before, the answer
was a new column, which turns integration data into core-schema churn.

An extension field is that join without the column. Each consumer gets a
namespace, writes whatever JSON it likes into it, and reads it back inline on
ticket show. A backend bitwing has never heard of needs no schema change, no
coordination, and no permission.

bitwing stores and serves this data and never interprets it. It checks that a
payload is a well-formed JSON object under 64 KiB, and checks nothing else,
ever. No turn derivation, gate, or state transition reads an extension value,
and none may: the moment one does, bitwing has learned the consumer's model
and the decoupling is undone.

So what bitwing must enforce stays a real column, and only what it merely
carries belongs here:

  enforced, stays first-class          opaque, belongs in ext
  turn, it says who acts next          which runner or lane is on it
  blockers, they gate completion       a link back to the run
  escalation audience and level        a runner's own stage name
  cost, the spend caps sum it          an executor run id

The one display convention: a payload carrying both url and label renders as a
link. That is a convention, not a schema -- a namespace ignoring it works just
as well, and nothing about the ticket changes either way.

The owner of a namespace owns its lifecycle. bitwing does not expire or tidy
stale values.

Examples:
  bitwing ticket ext set -i BW-12 --ns runner --data '{"run_url":"http://localhost:4780/runs/91","lane":"builder"}'
  bitwing ticket ext set -i BW-12 --ns runner --data-file run.json
  bitwing ticket ext get -i BW-12 --ns runner
  bitwing ticket ext list -i BW-12
  bitwing ticket ext clear -i BW-12 --ns runner`,
	}
	cmd.AddCommand(extSetCmd(), extGetCmd(), extListCmd(), extClearCmd())
	return cmd
}

func extSetCmd() *cli.Command {
	var ticketID, ns, data string
	cmd := &cli.Command{
		Use:   "set",
		Short: "Write a namespace's payload on a ticket, replacing what was there",
		Long: `Namespaces do not merge. The owner of a namespace owns all of it, so a set
writes the whole value and a partial update means reading, editing, and setting
back.

The payload must be a JSON object under 64 KiB. Use --data-file (or "-" for
stdin) to keep JSON off the command line, where quoting and braces otherwise
trip shell guards.

Examples:
  bitwing ticket ext set -i BW-12 --ns runner --data '{"run_url":"http://localhost:4780/runs/91","lane":"builder"}'
  bitwing ticket ext set -i BW-12 --ns cursor --data-file payload.json`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			if err := cli.CheckRequired(cmd, "id", "ns"); err != nil {
				return err
			}
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			payload, err := resolveBodyFlag(cmd, "data", data, "data-file")
			if err != nil {
				return err
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			set, err := l.SetTicketExt(cmd.Context(), ledger.SetTicketExtRequest{
				Key: ticketID, Namespace: ns, Data: []byte(payload),
			})
			if err != nil {
				return err
			}
			return emitExt(cmd, format, set.Field, "set")
		},
	}
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key", "", ""))
	cmd.Flags().StringVar(&ns, "ns", "", cli.Flag(cli.Required, "Namespace that owns this payload", "runner, cursor, codex", ""))
	cmd.Flags().StringVar(&data, "data", "", cli.Flag(cli.Optional, "JSON object to store", "", ""))
	addBodyFileFlag(cmd, "data-file", "Read the JSON object from a file")
	return cmd
}

func extGetCmd() *cli.Command {
	var ticketID, ns string
	cmd := &cli.Command{
		Use:   "get",
		Short: "Read one namespace's payload back",
		Long: `Returns exactly what was set, byte for byte. A namespace that was never set
is an error rather than an empty object, because "nothing is stored here" and
"something empty is stored here" are different answers and a caller that cannot
tell them apart will guess wrong.

Examples:
  bitwing ticket ext get -i BW-12 --ns runner`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			if err := cli.CheckRequired(cmd, "id", "ns"); err != nil {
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
			got, err := l.GetTicketExt(cmd.Context(), ledger.GetTicketExtRequest{Key: ticketID, Namespace: ns})
			if err != nil {
				return err
			}
			if format == cliout.JSON {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), string(got.Field.Data))
				return err
			}
			return emitExt(cmd, format, got.Field, "")
		},
	}
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key", "", ""))
	cmd.Flags().StringVar(&ns, "ns", "", cli.Flag(cli.Required, "Namespace to read", "runner, cursor, codex", ""))
	return cmd
}

func extListCmd() *cli.Command {
	var ticketID string
	cmd := &cli.Command{
		Use:   "list",
		Short: "List every namespace on a ticket",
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
			listed, err := l.ListTicketExt(cmd.Context(), ledger.ListTicketExtRequest{Key: ticketID})
			if err != nil {
				return err
			}
			switch format {
			case cliout.JSON:
				for _, field := range listed.Fields {
					if err := cliout.EmitJSON(cmd.OutOrStdout(), map[string]any{"namespace": field.Namespace, "bytes": len(field.Data), "updated_at": field.UpdatedAt}); err != nil {
						return err
					}
				}
				return nil
			case cliout.Plain:
				for _, f := range listed.Fields {
					fmt.Fprintln(cmd.OutOrStdout(), f.Namespace)
				}
				return nil
			default:
				out := cmd.OutOrStdout()
				if len(listed.Fields) == 0 {
					fmt.Fprintf(out, "no extension data on %s\n", listed.Ticket)
					return nil
				}
				for _, f := range listed.Fields {
					fmt.Fprintf(out, "%s  %d bytes  %s\n", cli.Cyan(f.Namespace), len(f.Data), ago(f.UpdatedAt))
				}
				return nil
			}
		},
	}
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key", "", ""))
	return cmd
}

func extClearCmd() *cli.Command {
	var ticketID, ns string
	cmd := &cli.Command{
		Use:   "clear",
		Short: "Remove one namespace, leaving every other one intact",
		Long: `Clearing is the owner's call. bitwing never expires or tidies extension
data on its own, because it has no idea when a value stopped being true.

Examples:
  bitwing ticket ext clear -i BW-12 --ns runner`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			if err := cli.CheckRequired(cmd, "id", "ns"); err != nil {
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
			cleared, err := l.ClearTicketExt(cmd.Context(), ledger.ClearTicketExtRequest{Key: ticketID, Namespace: ns})
			if err != nil {
				return err
			}
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), map[string]any{
					"ticket": cleared.Ticket, "namespace": cleared.Namespace, "removed": cleared.Removed,
				})
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), ns)
				return nil
			default:
				if !cleared.Removed {
					fmt.Fprintf(cmd.OutOrStdout(), "%s had no %q extension data\n", cleared.Ticket, cleared.Namespace)
					return nil
				}
				fmt.Fprintf(cmd.OutOrStdout(), "cleared %s on %s\n", cli.Cyan(cleared.Namespace), cleared.Ticket)
				return nil
			}
		},
	}
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key", "", ""))
	cmd.Flags().StringVar(&ns, "ns", "", cli.Flag(cli.Required, "Namespace to remove", "runner, cursor, codex", ""))
	return cmd
}

func emitExt(cmd *cli.Command, format cliout.Format, f work.ExtField, verb string) error {
	switch format {
	case cliout.JSON:
		return cliout.EmitJSON(cmd.OutOrStdout(), f)
	case cliout.Plain:
		fmt.Fprintln(cmd.OutOrStdout(), f.Namespace)
		return nil
	default:
		out := cmd.OutOrStdout()
		if verb != "" {
			fmt.Fprintf(out, "%s %s\n", verb, cli.Cyan(f.Namespace))
		}
		fmt.Fprintf(out, "  %s\n", string(f.Data))
		return nil
	}
}
