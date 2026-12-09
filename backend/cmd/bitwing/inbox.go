package main

import (
	"fmt"
	"text/tabwriter"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func inboxCmd() *cli.Command {
	cmd := &cli.Command{
		Use:     "inbox",
		Aliases: []string{"needs-you", "attention"},
		Short:   "Everything awaiting the human, in one ranked view",
		Long: `The needs-you inbox pulls every human-attention signal across the board into
one ranked list: a ticket's open decision, a chore whose configured escalation
is due after a failed attempt, an open ticket that is overdue or due within 7
days, a workflow run in progress with no event for more than 3 days, and
finished work the human has not yet acknowledged. Each row names what is
awaited and the next command to run.

Decisions lead, with the longest wait first, then due tickets, earliest due date
first, then stalled workflow runs, longest idle first. A snoozed ticket stays
out of the inbox until its snooze ends, so snooze a dated obligation until its
lead date and set --due to its deadline. Recording a step, finishing or
cancelling a stalled run clears its row.
Acknowledgements (finished work awaiting your after-the-fact eyeball) gate
nothing, so they are hidden by default and counted; pass --all to include them.
The dashboard renders the same list on Home.

Examples:
  bitwing inbox
  bitwing needs-you --all
  bitwing inbox -o json
  bitwing inbox -o plain`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			all, err := cmd.Flags().GetBool("all")
			if err != nil {
				return err
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			inbox, err := l.Inbox(cmd.Context(), ledger.InboxRequest{IncludeAcks: all})
			if err != nil {
				return err
			}
			return emitInbox(cmd, format, inbox.Inbox)
		},
	}
	cmd.Flags().Bool("all", false, "Include acknowledgements (finished work awaiting your eyeball); they gate nothing and are hidden by default")
	return cmd
}

// inboxKindSummary is a reserved value in the same `kind` namespace item lines
// use, so a consumer reads `kind` on every line: "summary" is the head,
// anything else is an item.
const inboxKindSummary = "summary"

// inboxSummary leads the NDJSON stream rather than wrapping it, because an
// envelope is what makes the rows unreadable to a truncating reader.
type inboxSummary struct {
	Kind       string `json:"kind"`
	ItemCount  int    `json:"item_count"`
	HiddenAcks int    `json:"hidden_acks,omitempty"`
}

func emitInbox(cmd *cli.Command, format cliout.Format, inbox work.NeedsHuman) error {
	out := cmd.OutOrStdout()
	switch format {
	case cliout.JSON:
		summary := inboxSummary{Kind: inboxKindSummary, ItemCount: len(inbox.Items), HiddenAcks: inbox.HiddenAcks}
		if err := cliout.EmitJSON(out, summary); err != nil {
			return err
		}
		return cliout.EmitNDJSON(out, inbox.Items)
	case cliout.Plain:
		for _, it := range inbox.Items {
			fmt.Fprintf(out, "%s\t%s\t%s\n", it.Kind, attentionWho(it), it.Action)
		}
		return nil
	default:
		if inbox.Empty() {
			if inbox.HiddenAcks > 0 {
				fmt.Fprintf(out, "nothing is gating you. %s\n", hiddenAcksHint(inbox.HiddenAcks, cmd.CommandPath()))
				return nil
			}
			fmt.Fprintln(out, "nothing is waiting on you. all clear.")
			return nil
		}
		fmt.Fprintf(out, "%s\n\n", attentionHeader(len(inbox.Items)))
		w := tabwriter.NewWriter(out, 2, 4, 2, ' ', 0)
		fmt.Fprintln(w, "KIND\tWHO\tAGE\tWHAT\tRESOLVE")
		for _, it := range inbox.Items {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
				it.Kind, attentionWho(it), attentionAge(it), attentionWhat(it), it.Action)
		}
		if err := w.Flush(); err != nil {
			return err
		}
		if inbox.HiddenAcks > 0 {
			fmt.Fprintf(out, "\n%s\n", hiddenAcksHint(inbox.HiddenAcks, cmd.CommandPath()))
		}
		return nil
	}
}

// hiddenAcksHint names the actual invocation path, so the hint stays correct
// wherever the command is mounted.
func hiddenAcksHint(n int, cmdPath string) string {
	noun := "acknowledgement"
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s hidden -- %s --all to show.", n, noun, cmdPath)
}

func attentionWho(it work.AttentionItem) string {
	if it.Ticket != "" {
		return it.Ticket
	}
	if it.Chore != "" {
		return "chore:" + it.Chore
	}
	if it.Run != "" {
		return it.Run
	}
	return "-"
}

// A due row's deadline, and a stalled run's unfinished step and idle time, say
// more than how long the row has been in view.
func attentionAge(it work.AttentionItem) string {
	if it.Kind == work.AwaitDue || it.Kind == work.AwaitStalled {
		return it.Detail
	}
	return ago(it.Since)
}

// attentionWhat prefers the escalation question over the ticket title, so the
// decision reads in place.
func attentionWhat(it work.AttentionItem) string {
	if it.Kind == work.AwaitDecision && it.Detail != "" {
		return truncate(it.Detail, 48)
	}
	return truncate(it.Subject, 48)
}

func attentionHeader(n int) string {
	if n == 1 {
		return "1 thing needs you"
	}
	return fmt.Sprintf("%d things need you", n)
}

// truncate shortens s to at most n runes, marking elision with an ellipsis.
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n <= 1 {
		return string(r[:n])
	}
	return string(r[:n-1]) + "…"
}
