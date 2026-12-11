package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/bitwingconfig"
	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// openLocalStore opens this machine's ledger file. Local-only commands use it
// directly; ledger verbs go through openLedger, which follows the profile.
func openLocalStore(ctx context.Context) (*work.Store, error) {
	s, err := work.Open(ctx, work.DBPath())
	if err != nil {
		return nil, err
	}
	return s, nil
}

func actorName() string { return bitwingconfig.DefaultActor() }

// An opaque id bitwing only compares, so a caller with concurrent lanes should
// set BITWING_HOLDER per lane. The actor fallback makes claims idempotent.
func holderFromEnv(actor string) string {
	if h := strings.TrimSpace(os.Getenv("BITWING_HOLDER")); h != "" {
		return h
	}
	return actor
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

func ticketCmd() *cli.Command {
	cmd := &cli.Command{
		Use:     "ticket",
		Aliases: []string{"t"},
		Short:   "Track work items in the central bitwing database",
		Long: `Tickets live outside any single repository in ~/.bitwing/bitwing.db and
can reference repos, carry labels, and be collected into lightweight groups (see bitwing group).

Output is pretty on a terminal and JSON when piped; -o overrides.

Examples:
  bitwing ticket create -t "Improve queue navigation" -p P1 -l cli -r bitwing
  bitwing ticket list --status in_flight -o json
  bitwing ticket list -g G-3
  bitwing ticket status -i BW-3 -s in_flight
  bitwing ticket comment -i BW-3 -m "blocked on schema decision"`,
	}
	cmd.AddCommand(ticketCreateCmd(), ticketListCmd(), ticketShowCmd(), ticketStatusCmd(),
		ticketWorkflowCmd(), ticketTransitionsCmd(), ticketTransitionCmd(), ticketTransitionOccurrencesCmd(), ticketEvidenceCmd(), ticketRecordLandingsCmd(),
		ticketContractCmd(), ticketStageCmd(),
		ticketEditCmd(), snoozeCmd(false, false), snoozeCmd(false, true), ticketDeferCmd(), ticketAckCmd(), ticketLabelCmd(), ticketCommentCmd(), ticketReportCmd(), ticketExportCmd(),
		ticketHistoryCmd(), ticketRevertCmd(), ticketEventsCmd(), ticketTimelineCmd(), ticketLinkCmd(), ticketUnlinkCmd(),
		ticketCloseCmd(), queueCmd(), escalationCmd(), deliveryCmd(), extCmd())
	return cmd
}

func ticketCreateCmd() *cli.Command {
	var title, body, priority, effort, repo, status, due, groupKey, workflowKey, workflowState string
	var workflowVersion int
	var labels []string
	var scaffold bool
	cmd := &cli.Command{
		Use:   "create",
		Short: "Create a ticket",
		Long: `Create a ticket. A ticket is readable by structure: lead its body with a
Summary, then What and Why (Background is optional). Run with --scaffold to
print the template; a non-empty body that omits a required section is rejected.
A title-only ticket needs no body. Closing the ticket later takes a different
shape -- the closing report from ` + "`bitwing ticket report --scaffold`" + ` -- which
` + "`ticket status -s done --report-file`" + ` validates before it writes anything.

A ticket records intent. It does not name who dispatches the work or fix how it
merges. Review, testing, documentation, changelog, release, and
independent-verification decisions belong to a delivery contract, which requires
an answer or a stated reason rather than one fixed merge path:

  bitwing ticket contract pin -i BW-3
  bitwing ticket contract show -i BW-3

Examples:
  bitwing ticket create --scaffold
  bitwing ticket create -t "Improve queue navigation" -p P1 --body-file body.md
  bitwing ticket create -t "Audit the cli surface" -g G-2`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if scaffold {
				return emitScaffold(cmd, format, work.CreateScaffold())
			}
			if title == "" {
				return fmt.Errorf("--title / -t is required\n  example: bitwing ticket create -t \"Improve queue navigation\" -p P1")
			}
			body, err = resolveBodyFlag(cmd, "body", body, "body-file")
			if err != nil {
				return err
			}
			if err := work.ValidateCreateBody(body); err != nil {
				return fmt.Errorf("%w\n  see the template: bitwing ticket create --scaffold", err)
			}
			var dueAt *time.Time
			if due != "" {
				d, err := work.ParseDueDate(due)
				if err != nil {
					return err
				}
				dueAt = &d
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			created, err := l.CreateTicket(cmd.Context(), ledger.CreateTicketRequest{
				Draft: work.Ticket{
					Title: title, Body: body, Status: status, Priority: priority,
					Effort: effort, Repo: repo, Labels: labels, DueAt: dueAt,
					WorkflowKey: workflowKey, WorkflowVersion: workflowVersion, WorkflowState: workflowState,
				},
				Group: groupKey,
				Actor: commandActor(cmd),
			})
			if err != nil {
				return err
			}
			t := created.Ticket
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), t)
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), t.Key)
				return nil
			default:
				line := ticketLine(t)
				if t.Group != "" {
					line += "  in " + cli.Cyan(t.Group)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", cli.Green("created"), line)
				return nil
			}
		},
	}
	addAuthorFlag(cmd)
	cmd.Flags().StringVarP(&title, "title", "t", "", cli.Flag(cli.Required, "Ticket title", "", ""))
	cmd.Flags().StringVarP(&body, "body", "b", "", cli.Flag(cli.Optional, "Ticket description", "", ""))
	addBodyFileFlag(cmd, "body-file", "Read the ticket description from a file")
	cmd.Flags().StringVarP(&priority, "priority", "p", "", cli.Flag(cli.Optional, "Priority", "P0, P1, P2, P3", "P2"))
	cmd.Flags().StringVarP(&effort, "effort", "e", "", cli.Flag(cli.Optional, "Effort estimate", strings.Join(work.Efforts, ", "), "unestimated"))
	cmd.Flags().StringVarP(&repo, "repo", "r", "", cli.Flag(cli.Optional, "Repository this ticket references", "", ""))
	cmd.Flags().StringVarP(&status, "status", "s", "", cli.Flag(cli.Optional, "Initial status", strings.Join(work.TicketStatuses, ", "), work.StatusTriage))
	cmd.Flags().StringVarP(&groupKey, "group", "g", "", cli.Flag(cli.Optional, "Group to file the ticket into", "G-<n>", "ungrouped"))
	cmd.Flags().StringVar(&workflowKey, "workflow", "", cli.Flag(cli.Optional, "Workflow key", "", work.DefaultWorkflowKey))
	cmd.Flags().IntVar(&workflowVersion, "workflow-version", 0, cli.Flag(cli.Optional, "Pinned workflow version", "positive integer", "latest"))
	cmd.Flags().StringVar(&workflowState, "workflow-state", "", cli.Flag(cli.Optional, "Initial workflow state", "", "workflow initial state"))
	cmd.Flags().StringSliceVarP(&labels, "label", "l", nil, cli.Flag(cli.Optional, "Label (repeatable)", "", ""))
	cmd.Flags().StringVar(&due, "due", "", cli.Flag(cli.Optional, "Due date (plain date, e.g. 2026-01-31)", "", "none"))
	cmd.Flags().BoolVar(&scaffold, "scaffold", false, cli.Flag(cli.Optional, "Print the ticket-body template and exit, creating nothing", "", ""))
	return cmd
}

func emitScaffold(cmd *cli.Command, format cliout.Format, text string) error {
	if format == cliout.JSON {
		return cliout.WriteText(cmd.OutOrStdout(), format, "document", text)
	}
	fmt.Fprint(cmd.OutOrStdout(), text)
	return nil
}

func ticketListCmd() *cli.Command {
	var f work.TicketFilter
	var snooze string
	var dueWithin int
	cmd := &cli.Command{
		Use:   "list",
		Short: "List tickets (done and cancelled hidden unless --all)",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("due-within") {
				f.DueWithin = &dueWithin
			}
			ackOnly, unackOnly := cmd.Flags().Changed("acknowledged"), cmd.Flags().Changed("unacknowledged")
			if ackOnly && unackOnly {
				return fmt.Errorf("pass either --acknowledged or --unacknowledged, not both")
			}
			if ackOnly || unackOnly {
				f.Acknowledged = &ackOnly
			}
			if err := work.ValidateTurnFilter(f.Turn); err != nil {
				return err
			}
			f.Snooze = work.SnoozeFilter(snooze)
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			listed, err := l.ListTickets(cmd.Context(), ledger.ListTicketsRequest{Filter: f})
			if err != nil {
				return err
			}
			tickets := listed.Tickets
			switch format {
			case cliout.JSON:
				return cliout.EmitNDJSON(cmd.OutOrStdout(), ticketIndex(tickets))
			case cliout.Plain:
				for _, t := range tickets {
					fmt.Fprintln(cmd.OutOrStdout(), t.Key)
				}
				return nil
			default:
				if len(tickets) == 0 {
					fmt.Fprintln(cmd.OutOrStdout(), "no tickets match; create one: bitwing ticket create -t \"<title>\"")
					return nil
				}
				w := tabwriter.NewWriter(cmd.OutOrStdout(), 2, 4, 2, ' ', 0)
				fmt.Fprintln(w, "ID\tPRI\tEFF\tSTATUS\tTURN\tACK\tGROUP\tDUE\tREPO\tTITLE\tLABELS")
				now := time.Now()
				for _, t := range tickets {
					fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
						t.Key, t.Priority, t.Effort, t.Status, turnLabel(t.Turn), ackCell(t), t.Group, dueCell(t, now), t.Repo, t.Title+snoozeMark(t.EffectiveSnoozedUntil), strings.Join(t.Labels, ","))
				}
				return w.Flush()
			}
		},
	}
	cmd.Flags().StringVarP(&f.Status, "status", "s", "", cli.Flag(cli.Optional, "Filter by status", strings.Join(work.TicketStatuses, ", "), ""))
	cmd.Flags().StringVar(&f.Turn, "turn", "", cli.Flag(cli.Optional, "Filter by which party the ticket waits on", strings.Join(work.TurnFilterValues, ", "), ""))
	cmd.Flags().StringVarP(&f.Priority, "priority", "p", "", cli.Flag(cli.Optional, "Filter by priority", "P0, P1, P2, P3", ""))
	cmd.Flags().StringVarP(&f.Effort, "effort", "e", "", cli.Flag(cli.Optional, "Filter by effort", strings.Join(work.Efforts, ", "), ""))
	cmd.Flags().StringVarP(&f.Repo, "repo", "r", "", cli.Flag(cli.Optional, "Filter by repo", "", ""))
	cmd.Flags().StringVarP(&f.Group, "group", "g", "", cli.Flag(cli.Optional, "Filter by group, including its child groups", "G-<n>", ""))
	cmd.Flags().StringVarP(&f.Label, "label", "l", "", cli.Flag(cli.Optional, "Filter by label", "", ""))
	cmd.Flags().StringVarP(&f.Query, "search", "q", "", cli.Flag(cli.Optional, "Plaintext search over key, title, body; -term excludes", "", ""))
	cmd.Flags().StringVar(&snooze, "snooze", "active", cli.Flag(cli.Optional, "Snooze visibility", "active|all|snoozed", "active"))
	cmd.Flags().BoolVar(&f.All, "all", false, cli.Flag(cli.Optional, "Include done and cancelled tickets", "", ""))
	cmd.Flags().BoolVar(&f.Escalated, "escalated", false, cli.Flag(cli.Optional, "Only tickets with an open escalation, whichever party holds it", "", ""))
	cmd.Flags().BoolVar(&f.Overdue, "overdue", false, cli.Flag(cli.Optional, "Only tickets past their due date", "", ""))
	cmd.Flags().IntVar(&dueWithin, "due-within", 0, cli.Flag(cli.Optional, "Only tickets due within N days (overdue included)", "", ""))
	cmd.Flags().Bool("acknowledged", false, cli.Flag(cli.Optional, "Only tickets the human has acknowledged", "", ""))
	cmd.Flags().Bool("unacknowledged", false, cli.Flag(cli.Optional, "Only tickets the human has not yet acknowledged", "", ""))
	return cmd
}

// Drops the body and WorkflowMeta: on a 333-ticket listing the body alone was
// 586KB, 79% of the payload, and WorkflowMeta restates the line's own fields.
func ticketIndex(tickets []work.Ticket) []work.Ticket {
	out := make([]work.Ticket, len(tickets))
	for i, t := range tickets {
		t.Body = ""
		t.WorkflowMeta = nil
		out[i] = t
	}
	return out
}

func turnLabel(turn string) string {
	if turn == work.TurnNone {
		return "none"
	}
	return turn
}

func ackCell(t work.Ticket) string {
	if t.AcknowledgedAt != nil {
		return "✓"
	}
	return "-"
}

// The overdue marker stays uncolored so tabwriter counts its width correctly.
func dueCell(t work.Ticket, now time.Time) string {
	if t.DueAt == nil {
		return "-"
	}
	d := t.DueAt.Format(work.DateLayout)
	if t.Overdue(now) {
		return d + "!"
	}
	return d
}

func awaitingLine(aw work.AwaitingHuman) string {
	switch aw.Kind {
	case work.AwaitDecision:
		return fmt.Sprintf("awaiting decision (raised by %s %s): %s\n      %s",
			aw.By, ago(aw.Since), aw.Detail, aw.Action)
	case work.AwaitAck:
		return fmt.Sprintf("awaiting ack (done %s)\n      %s", ago(aw.Since), aw.Action)
	default:
		return fmt.Sprintf("awaiting %s (since %s)\n      %s", aw.Kind, ago(aw.Since), aw.Action)
	}
}

type ticketWithComments struct {
	work.Ticket
	Escalation *work.Escalation `json:"escalation,omitempty"`
	Comments   []work.Comment   `json:"comments,omitempty"`
	Blocks     []linkRef        `json:"blocks,omitempty"`
	Blockers   []linkRef        `json:"blockers,omitempty"`
	Relates    []linkRef        `json:"relates,omitempty"`
	// bitwing serves Ext and never interprets it; see internal/work/ext.go.
	Ext map[string]json.RawMessage `json:"ext,omitempty"`
}

type linkRef struct {
	Key    string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

func linkRefs(ts []work.Ticket) []linkRef {
	out := make([]linkRef, 0, len(ts))
	for _, t := range ts {
		out = append(out, linkRef{Key: t.Key, Title: t.Title, Status: t.Status})
	}
	return out
}

func scoreTotal(sc *work.Score) string {
	if sc == nil {
		return "-"
	}
	return fmt.Sprintf("%d", sc.Total)
}

func scoreBreakdown(sc work.Score) string {
	if len(sc.Terms) == 0 {
		return fmt.Sprintf("%d", sc.Total)
	}
	parts := make([]string, 0, len(sc.Terms))
	for _, t := range sc.Terms {
		parts = append(parts, fmt.Sprintf("%s (%d)", t.Label, t.Points))
	}
	return fmt.Sprintf("%d = %s", sc.Total, strings.Join(parts, " + "))
}

func ticketShowCmd() *cli.Command {
	var ticketID string
	cmd := &cli.Command{
		Use:   "show",
		Short: "Show a ticket with its comments",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if ticketID == "" {
				return fmt.Errorf("--id / -i is required\n  example: bitwing ticket show -i BW-3")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			shown, err := l.ShowTicket(cmd.Context(), ledger.ShowTicketRequest{Ticket: ticketID})
			if err != nil {
				return err
			}
			t, comments, extFields := shown.Ticket, shown.Comments, shown.ExtFields
			blocks, blockedBy, relates := shown.Blocks, shown.BlockedBy, shown.Relates
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), ticketWithComments{
					Ticket: t, Escalation: shown.Escalation, Comments: comments,
					Blocks: linkRefs(blocks), Blockers: linkRefs(blockedBy), Relates: linkRefs(relates),
					Ext: shown.Ext,
				})
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), t.Key)
				return nil
			default:
				out := cmd.OutOrStdout()
				fmt.Fprintf(out, "%s  %s\n", cli.Cyan(t.Key), t.Title)
				fmt.Fprintf(out, "  status: %s   priority: %s\n", t.Status, t.Priority)
				if t.EffectiveSnoozedUntil != nil {
					fmt.Fprintf(out, " %s", snoozeMark(t.EffectiveSnoozedUntil))
					if t.SnoozedByGroup != "" {
						fmt.Fprintf(out, " · snoozed by %s", t.SnoozedByGroup)
					}
					fmt.Fprintln(out)
				}
				fmt.Fprintf(out, "  turn: %s\n", turnLabel(t.Turn))
				if t.Repo != "" {
					fmt.Fprintf(out, "  repo: %s\n", t.Repo)
				}
				if len(t.Labels) > 0 {
					fmt.Fprintf(out, "  labels: %s\n", strings.Join(t.Labels, ", "))
				}
				if t.Rank != nil {
					fmt.Fprintf(out, "  rank: %d\n", *t.Rank)
				}
				if t.DeferReason != "" {
					fmt.Fprintf(out, "  deferred: %s\n", t.DeferReason)
				}
				if t.CancelReason != "" {
					fmt.Fprintf(out, "  cancelled: %s\n", t.CancelReason)
				}
				if t.DuplicateOf != "" {
					fmt.Fprintf(out, "  duplicate of: %s\n", cli.Cyan(t.DuplicateOf))
				}
				if len(t.Duplicates) > 0 {
					fmt.Fprintf(out, "  duplicates: %s\n", strings.Join(t.Duplicates, ", "))
				}
				if t.DueAt != nil {
					marker := ""
					if t.Overdue(time.Now()) {
						marker = " " + cli.Red("(overdue)")
					}
					fmt.Fprintf(out, "  due: %s%s\n", t.DueAt.Format(work.DateLayout), marker)
				}
				if t.Score != nil {
					fmt.Fprintf(out, "  score: %s\n", scoreBreakdown(*t.Score))
				}
				fmt.Fprintf(out, "  created: %s   updated: %s\n", ago(t.CreatedAt), ago(t.UpdatedAt))
				for _, aw := range t.Awaiting {
					fmt.Fprintf(out, "  %s %s\n", cli.Yellow("⏳"), awaitingLine(aw))
				}
				printLinks(out, "blocks", blocks)
				printLinks(out, "blocked by", blockedBy)
				printLinks(out, "relates to", relates)
				for _, l := range work.ExtLinks(extFields) {
					fmt.Fprintf(out, "  %s: %s  %s\n", l.Namespace, l.Label, cli.Cyan(l.URL))
				}
				for _, f := range extFields {
					fmt.Fprintf(out, "  ext %s: %s\n", f.Namespace, string(f.Data))
				}
				if t.Body != "" {
					fmt.Fprintf(out, "\n%s\n", t.Body)
				}
				for _, c := range comments {
					fmt.Fprintf(out, "\n%s (%s):\n  %s\n", cli.Yellow(c.Author), ago(c.CreatedAt), c.Body)
				}
				return nil
			}
		},
	}
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key (e.g. BW-3)", "", ""))
	return cmd
}

// emitUpdatedTicket renders the one shape every single-field ticket edit shares.
func emitUpdatedTicket(cmd *cli.Command, format cliout.Format, t work.Ticket) error {
	switch format {
	case cliout.JSON:
		return cliout.EmitJSON(cmd.OutOrStdout(), t)
	case cliout.Plain:
		fmt.Fprintln(cmd.OutOrStdout(), t.Key)
		return nil
	default:
		fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", cli.Green("updated"), ticketLine(t))
		return nil
	}
}

func ticketLine(t work.Ticket) string {
	parts := []string{cli.Cyan(t.Key), t.Priority, t.Status}
	parts = append(parts, t.Title)
	if len(t.Labels) > 0 {
		parts = append(parts, "["+strings.Join(t.Labels, ",")+"]")
	}
	return strings.Join(parts, "  ")
}

func ticketCloseCmd() *cli.Command {
	var ticketID, dupOf string
	cmd := &cli.Command{
		Use:   "close",
		Short: "Close a ticket as a duplicate of another, redirecting to the survivor",
		Long: `Close a ticket as a duplicate: cancel it and record the canonical
ticket it folds into. The closed ticket shows "duplicate of BW-m" with a link
through, and the survivor lists what folded into it. This is a one-time
decision recorded as a redirect pointer, not a standing link (see ticket link).

  bitwing ticket close -i BW-12 --duplicate-of BW-5`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if ticketID == "" {
				return fmt.Errorf("--id / -i is required\n  example: bitwing ticket close -i BW-12 --duplicate-of BW-5")
			}
			if dupOf == "" {
				return fmt.Errorf("--duplicate-of is required\n  example: bitwing ticket close -i BW-12 --duplicate-of BW-5")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			closed, err := l.CloseTicket(cmd.Context(), ledger.CloseTicketRequest{
				Ticket: ticketID, DuplicateOf: dupOf, Actor: commandActor(cmd),
			})
			if err != nil {
				return err
			}
			t := closed.Ticket
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), t)
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), t.Key)
				return nil
			default:
				fmt.Fprintf(cmd.OutOrStdout(), "%s %s  duplicate of %s\n",
					cli.Green("closed"), ticketLine(t), cli.Cyan(t.DuplicateOf))
				return nil
			}
		},
	}
	addAuthorFlag(cmd)
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key to close (e.g. BW-12)", "", ""))
	cmd.Flags().StringVar(&dupOf, "duplicate-of", "", cli.Flag(cli.Required, "Canonical ticket this folds into (e.g. BW-5)", "", ""))
	return cmd
}

func ticketEditCmd() *cli.Command {
	var ticketID string
	cmd := &cli.Command{
		Use:   "edit",
		Short: "Edit ticket fields",
		Long: `Edit a ticket's descriptive fields: title, body, priority, effort, repo, due
date, and queue rank.

Review, testing, documentation, changelog, release, and independent-verification
decisions are not ticket fields and are not one fixed lifecycle. Pin a delivery
contract and record each decision, or mark it not applicable with a reason:

  bitwing ticket contract pin -i BW-3
  bitwing ticket contract show -i BW-3

Examples:
  bitwing ticket edit -i BW-3 --rank 3
  bitwing ticket edit -i BW-3 --rank-top
  bitwing ticket edit -i BW-3 --rank-before BW-5`,
		Args: cli.NoArgs,
	}
	addAuthorFlag(cmd)
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key (e.g. BW-3)", "", ""))
	title := cmd.Flags().String("title", "", cli.Flag(cli.Optional, "New title", "", ""))
	body := cmd.Flags().StringP("body", "b", "", cli.Flag(cli.Optional, "New description", "", ""))
	addBodyFileFlag(cmd, "body-file", "Read the new description from a file")
	priority := cmd.Flags().StringP("priority", "p", "", cli.Flag(cli.Optional, "New priority", "P0, P1, P2, P3", ""))
	effort := cmd.Flags().StringP("effort", "e", "", cli.Flag(cli.Optional, "New effort estimate", strings.Join(work.Efforts, ", "), ""))
	repo := cmd.Flags().StringP("repo", "r", "", cli.Flag(cli.Optional, "New repo reference", "", ""))
	rank := cmd.Flags().Int("rank", 0, cli.Flag(cli.Optional, "Insert at this queue position, cascading the rest down; 0 clears the rank", "", "unranked"))
	_ = cmd.Flags().Bool("rank-top", false, cli.Flag(cli.Optional, "Move to the front of the ranked queue", "", ""))
	_ = cmd.Flags().Bool("rank-bottom", false, cli.Flag(cli.Optional, "Move to the back of the ranked queue", "", ""))
	rankBefore := cmd.Flags().String("rank-before", "", cli.Flag(cli.Optional, "Move to just ahead of another ranked ticket (e.g. BW-3)", "", ""))
	rankAfter := cmd.Flags().String("rank-after", "", cli.Flag(cli.Optional, "Move to just behind another ranked ticket (e.g. BW-3)", "", ""))
	due := cmd.Flags().String("due", "", cli.Flag(cli.Optional, "Due date (plain date, e.g. 2026-01-31); empty clears it", "", ""))
	cmd.RunE = func(cmd *cli.Command, args []string) error {
		format, err := cliout.Resolve(cmd)
		if err != nil {
			return err
		}
		if ticketID == "" {
			return fmt.Errorf("--id / -i is required\n  example: bitwing ticket edit -i BW-3 --rank 3")
		}
		f := cmd.Flags()

		var u work.TicketUpdate
		if f.Changed("title") {
			u.Title = title
		}
		if f.Changed("body") || f.Changed("body-file") {
			resolved, err := resolveBodyFlag(cmd, "body", *body, "body-file")
			if err != nil {
				return err
			}
			u.Body = &resolved
		}
		if f.Changed("priority") {
			u.Priority = priority
		}
		if f.Changed("effort") {
			u.Effort = effort
		}
		if f.Changed("repo") {
			u.Repo = repo
		}
		// safety: a rerank cascades the queue; only --rank 0 rides the plain field set.
		rerankFlags := 0
		for _, name := range []string{"rank-top", "rank-bottom", "rank-before", "rank-after"} {
			if f.Changed(name) {
				rerankFlags++
			}
		}
		if f.Changed("rank") && *rank > 0 {
			rerankFlags++
		}
		if rerankFlags > 1 {
			return fmt.Errorf("pass only one of --rank, --rank-top, --rank-bottom, --rank-before, --rank-after")
		}
		var rerank *ledger.TicketRerank
		switch {
		case f.Changed("rank-top"):
			rerank = &ledger.TicketRerank{Top: true}
		case f.Changed("rank-bottom"):
			rerank = &ledger.TicketRerank{Bottom: true}
		case f.Changed("rank-before"):
			rerank = &ledger.TicketRerank{Before: true, Ref: *rankBefore}
		case f.Changed("rank-after"):
			rerank = &ledger.TicketRerank{After: true, Ref: *rankAfter}
		case f.Changed("rank") && *rank > 0:
			rerank = &ledger.TicketRerank{At: *rank}
		case f.Changed("rank"):
			u.Rank = rank
		}
		if f.Changed("due") {
			u.Due = due
		}
		if u == (work.TicketUpdate{}) && rerank == nil {
			return fmt.Errorf("nothing to edit: pass --title, --body, --priority, --effort, --repo, --rank, --rank-top, --rank-bottom, --rank-before, --rank-after, or --due")
		}

		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		edited, err := l.EditTicket(cmd.Context(), ledger.EditTicketRequest{
			Ticket: ticketID, Update: u, Rerank: rerank, Actor: commandActor(cmd),
		})
		if err != nil {
			return err
		}
		return emitUpdatedTicket(cmd, format, edited.Ticket)
	}
	return cmd
}

func ticketDeferCmd() *cli.Command {
	var ticketID string
	cmd := &cli.Command{
		Use:   "defer",
		Short: "Set a triage ticket aside with a reason, or clear the mark",
		Long: `Mark a triage ticket deliberately deferred so triage can tell deferred work
from work never examined. A deferred ticket carries a one-line reason and drops
below the ranked line; --clear removes the mark and returns it to untriaged.
Deferring clears any rank, and ranking clears the defer mark; the two are
mutually exclusive triage outcomes.

Examples:
  bitwing ticket defer -i BW-3 -m "waiting on the API redesign"
  bitwing ticket defer -i BW-3 --clear`,
		Args: cli.NoArgs,
	}
	addAuthorFlag(cmd)
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key (e.g. BW-3)", "", ""))
	reason := cmd.Flags().StringP("message", "m", "", cli.Flag(cli.Optional, "One-line reason the ticket is deferred", "", ""))
	clear := cmd.Flags().Bool("clear", false, cli.Flag(cli.Optional, "Remove the defer mark and return the ticket to untriaged", "", ""))
	cmd.RunE = func(cmd *cli.Command, args []string) error {
		format, err := cliout.Resolve(cmd)
		if err != nil {
			return err
		}
		if ticketID == "" {
			return fmt.Errorf("--id / -i is required\n  example: bitwing ticket defer -i BW-3 -m \"waiting on the API redesign\"")
		}
		if !*clear && strings.TrimSpace(*reason) == "" {
			return fmt.Errorf("pass --message / -m with a reason, or --clear to remove the mark")
		}
		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		deferred, err := l.DeferTicket(cmd.Context(), ledger.DeferTicketRequest{
			Ticket: ticketID, Reason: *reason, Clear: *clear, Actor: commandActor(cmd),
		})
		if err != nil {
			return err
		}
		return emitUpdatedTicket(cmd, format, deferred.Ticket)
	}
	return cmd
}

func ticketAckCmd() *cli.Command {
	var ticketID string
	cmd := &cli.Command{
		Use:   "ack",
		Short: "Record that you personally inspected the result, or clear the mark",
		Long: `Acknowledge a ticket: record that you looked at the finished result and
are satisfied. This is a human inspection log, separate from any delivery-stage
review or verification evidence. It stamps acknowledged_at so you
can scan which done tickets you have eyeballed; --clear removes the mark.

List unacknowledged done work to triage the backlog:
  bitwing ticket list --status done --unacknowledged

--all sweeps the whole backlog in one step: it acknowledges every
done-but-unacknowledged ticket and prints how many it marked.

Examples:
  bitwing ticket ack -i BW-3
  bitwing ticket ack -i BW-3 --clear
  bitwing ticket ack --all`,
		Args: cli.NoArgs,
	}
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key (e.g. BW-3)", "", ""))
	clear := cmd.Flags().Bool("clear", false, cli.Flag(cli.Optional, "Remove the acknowledgement mark", "", ""))
	all := cmd.Flags().Bool("all", false, cli.Flag(cli.Optional, "Acknowledge every done-but-unacknowledged ticket", "", ""))
	cmd.RunE = func(cmd *cli.Command, args []string) error {
		switch {
		case *all && ticketID != "":
			return fmt.Errorf("--all and --id / -i are mutually exclusive; pick one")
		case !*all && ticketID == "":
			return fmt.Errorf("pass --id / -i for one ticket, or --all for every done-but-unacknowledged ticket\n  example: bitwing ticket ack -i BW-3")
		case *all && *clear:
			return fmt.Errorf("--clear applies to a single ticket; combine it with --id / -i")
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
		if !*all {
			acked, err := l.AcknowledgeTicket(cmd.Context(), ledger.AcknowledgeTicketRequest{
				Ticket: ticketID, Clear: *clear, Actor: commandActor(cmd),
			})
			if err != nil {
				return err
			}
			return emitUpdatedTicket(cmd, format, acked.Ticket)
		}
		swept, err := l.AcknowledgeTickets(cmd.Context(), ledger.AcknowledgeTicketsRequest{})
		if err != nil {
			return err
		}
		n := swept.Acknowledged
		switch format {
		case cliout.JSON:
			return cliout.EmitJSON(cmd.OutOrStdout(), map[string]int{"acknowledged": n})
		case cliout.Plain:
			fmt.Fprintln(cmd.OutOrStdout(), n)
			return nil
		default:
			fmt.Fprintf(cmd.OutOrStdout(), "%s %d done ticket(s)\n", cli.Green("acknowledged"), n)
			return nil
		}
	}
	return cmd
}

func ticketLabelCmd() *cli.Command {
	var remove bool
	var ticketID string
	var labels []string
	cmd := &cli.Command{
		Use:   "label",
		Short: "Add labels to a ticket (--rm to remove)",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if ticketID == "" {
				return fmt.Errorf("--id / -i is required\n  example: bitwing ticket label -i BW-3 -l cli")
			}
			if len(labels) == 0 {
				return fmt.Errorf("--label / -l is required\n  example: bitwing ticket label -i BW-3 -l cli -l backend")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			labeled, err := l.LabelTicket(cmd.Context(), ledger.LabelTicketRequest{
				Ticket: ticketID, Labels: labels, Remove: remove,
			})
			if err != nil {
				return err
			}
			t := labeled.Ticket
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), t)
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), strings.Join(t.Labels, "\n"))
				return nil
			default:
				fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", cli.Green("labels:"), strings.Join(t.Labels, ", "))
				return nil
			}
		},
	}
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key (e.g. BW-3)", "", ""))
	cmd.Flags().StringSliceVarP(&labels, "label", "l", nil, cli.Flag(cli.Required, "Label (repeatable)", "", ""))
	cmd.Flags().BoolVar(&remove, "rm", false, cli.Flag(cli.Optional, "Remove the labels instead of adding", "", ""))
	return cmd
}

func ticketCommentCmd() *cli.Command {
	var ticketID, message string
	cmd := &cli.Command{
		Use:   "comment",
		Short: "Add a comment to a ticket",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if ticketID == "" {
				return fmt.Errorf("--id / -i is required\n  example: bitwing ticket comment -i BW-3 -m \"blocked on schema decision\"")
			}
			message, err = resolveBodyFlag(cmd, "message", message, "body-file")
			if err != nil {
				return err
			}
			if message == "" {
				return fmt.Errorf("--message / -m (or --body-file) is required\n  example: bitwing ticket comment -i BW-3 -m \"blocked on schema decision\"")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			added, err := l.CommentTicket(cmd.Context(), ledger.CommentTicketRequest{
				Ticket: ticketID, Body: message, Actor: commandActor(cmd),
			})
			if err != nil {
				return err
			}
			c := added.Comment
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), c)
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), c.TicketKey)
				return nil
			default:
				fmt.Fprintf(cmd.OutOrStdout(), "%s comment on %s by %s\n", cli.Green("added"), cli.Cyan(c.TicketKey), c.Author)
				return nil
			}
		},
	}
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key (e.g. BW-3)", "", ""))
	cmd.Flags().StringVarP(&message, "message", "m", "", cli.Flag(cli.Required, "Comment body", "", ""))
	addBodyFileFlag(cmd, "body-file", "Read the comment body from a file")
	addAuthorFlag(cmd)
	return cmd
}

func ticketReportCmd() *cli.Command {
	var ticketID, body string
	var fromComment int64
	var scaffold, check bool
	cmd := &cli.Command{
		Use:   "report",
		Short: "Submit or show a ticket's closing report",
		Long: `A closing report grooms work into named sections a human reads as prose
and an agent reads as data. It owes every one of these headings: ` + strings.Join(work.FinishRequiredSections(), ", ") + `.
An empty answer is written as "none". Unit and Manual are scaffolded too and
stay optional: a change with no testable surface leaves them out.

Use peer headings for report sections (the scaffold uses ##). Nested headings
and fenced code stay inside their enclosing section. Duplicate section names,
including annotated variants, are rejected. --body and --body-file must contain
a report; omit both to read the latest. --author overrides $BITWING_AGENT and
$USER for submissions and backfills.

Submit a report with --body; the append-only comment stream is the record and
this command provides the groomed view over it. With no flags, show the latest
report. Run --scaffold to print the template or --check to validate a draft.

Use --from-comment <id> to lift an existing closing report that already
lives in the comment stream into the validated slot. It runs the same gates a
fresh handoff owes -- the structural sections plus any required Unit/Manual
evidence -- so an incomplete comment is rejected and its gap named, never
laundered into the slot. This repairs a ticket whose report reached
the comment stream but never the validated slot.

Examples:
  bitwing ticket report --scaffold
  bitwing ticket report --scaffold -i BW-12
  bitwing ticket report -i BW-12 --check --body-file report.md
  bitwing ticket report -i BW-12 --body-file report.md --author builder
  bitwing ticket report -i BW-12 --from-comment 3751
  bitwing ticket report -i BW-12 -o json`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			sourceFlags := cmd.Flags().Changed("body") || cmd.Flags().Changed("body-file") || cmd.Flags().Changed("from-comment")
			if scaffold && (sourceFlags || check) {
				return fmt.Errorf("--scaffold cannot be combined with a report source or --check")
			}
			if cmd.Flags().Changed("from-comment") && fromComment <= 0 {
				return fmt.Errorf("--from-comment must be a positive comment id")
			}
			if scaffold {
				text, err := finishScaffoldFor(cmd.Context(), ticketID)
				if err != nil {
					return err
				}
				return emitScaffold(cmd, format, text)
			}
			if ticketID == "" {
				return fmt.Errorf("--id / -i is required\n  example: bitwing ticket report -i BW-12")
			}
			body, err = resolveBodyFlag(cmd, "body", body, "body-file")
			if err != nil {
				return err
			}
			if (cmd.Flags().Changed("body") || cmd.Flags().Changed("body-file")) && strings.TrimSpace(body) == "" {
				return fmt.Errorf("--body / --body-file must contain a closing report; omit them to show the latest report")
			}
			if fromComment != 0 && body != "" {
				return fmt.Errorf("--from-comment cannot be combined with --body/--body-file; pick one report source")
			}
			if check && fromComment != 0 {
				return fmt.Errorf("--check cannot be combined with --from-comment; --check reads the draft you pass with --body/--body-file")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			answer, err := l.ReportTicket(cmd.Context(), ledger.ReportTicketRequest{
				Ticket: ticketID, Body: body, FromComment: fromComment, Check: check, Actor: commandActor(cmd),
			})
			if err != nil {
				return err
			}
			if check {
				return emitReportVerdict(cmd, format, answer.Key)
			}
			report := answer.Report
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), report)
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), report.Ticket)
				return nil
			default:
				printReport(cmd.OutOrStdout(), report)
				return nil
			}
		},
	}
	addAuthorFlag(cmd)
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key (e.g. BW-12)", "", ""))
	cmd.Flags().StringVarP(&body, "body", "b", "", cli.Flag(cli.Optional, "Report markdown to submit; omit to show the latest", "", ""))
	addBodyFileFlag(cmd, "body-file", "Read the report markdown from a file")
	cmd.Flags().Int64Var(&fromComment, "from-comment", 0, cli.Flag(cli.Optional, "Lift an existing comment (by id) on this ticket into the validated report slot after re-validating it", "", ""))
	cmd.Flags().BoolVar(&scaffold, "scaffold", false, cli.Flag(cli.Optional, "Print the report template and exit; with -i, tailored to that ticket's gates", "", ""))
	cmd.Flags().BoolVar(&check, "check", false, cli.Flag(cli.Optional, "Check the given report body against this ticket's handoff gate without storing it", "", ""))
	return cmd
}

func finishScaffoldFor(ctx context.Context, ticketID string) (string, error) {
	_ = ctx
	_ = ticketID
	return work.FinishScaffold(), nil
}

// emitReportVerdict renders the passing verdict of a stored-nothing --check.
func emitReportVerdict(cmd *cli.Command, format cliout.Format, key string) error {
	switch format {
	case cliout.JSON:
		return cliout.EmitJSON(cmd.OutOrStdout(), map[string]any{"ticket": key, "passes": true})
	case cliout.Plain:
		fmt.Fprintln(cmd.OutOrStdout(), key)
		return nil
	default:
		fmt.Fprintf(cmd.OutOrStdout(), "%s this report satisfies %s's handoff gate\n", cli.Green("ok"), cli.Cyan(key))
		return nil
	}
}

func printReport(out io.Writer, r work.TicketReport) {
	fmt.Fprintf(out, "%s closing report (by %s, %s)\n", cli.Cyan(r.Ticket), r.Author, ago(r.CreatedAt))
	for _, name := range work.FinishSectionOrder() {
		v := strings.TrimSpace(r.Sections[name])
		if v == "" {
			// safety: a waived ticket never owed these; empty would read as a gap.
			if work.IsFinishEvidenceSection(name) {
				continue
			}
			v = "-"
		}
		fmt.Fprintf(out, "\n%s\n  %s\n", cli.Yellow(name), strings.ReplaceAll(v, "\n", "\n  "))
	}
}

func ticketEventsCmd() *cli.Command {
	var ticketID string
	cmd := &cli.Command{
		Use:   "events",
		Short: "Show a ticket's lifecycle events oldest first",
		Long: `List every recorded lifecycle transition on a ticket: status, group,
turn, and workflow-state changes, each with the actor
and time. The stream is the source for the ticket timeline and work metrics.

Examples:
  bitwing ticket events -i BW-3
  bitwing ticket events -i BW-3 -o json`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if ticketID == "" {
				return fmt.Errorf("--id / -i is required\n  example: bitwing ticket events -i BW-3")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			listed, err := l.TicketEvents(cmd.Context(), ledger.TicketEventsRequest{Ticket: ticketID})
			if err != nil {
				return err
			}
			events := listed.Events
			switch format {
			case cliout.JSON:
				return cliout.EmitNDJSON(cmd.OutOrStdout(), events)
			case cliout.Plain:
				for _, e := range events {
					fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s\t%s\t%s\n", e.Kind, e.From, e.To, e.Actor, e.AuthorizedBy)
				}
				return nil
			default:
				if len(events) == 0 {
					fmt.Fprintf(cmd.OutOrStdout(), "no events recorded for %s yet\n", listed.Key)
					return nil
				}
				w := tabwriter.NewWriter(cmd.OutOrStdout(), 2, 4, 2, ' ', 0)
				fmt.Fprintln(w, "WHEN\tKIND\tFROM\tTO\tEXECUTED BY\tAUTHORIZED BY")
				for _, e := range events {
					fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", ago(e.CreatedAt), e.Kind, e.From, e.To, e.Actor, e.AuthorizedBy)
				}
				return w.Flush()
			}
		},
	}
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key (e.g. BW-3)", "", ""))
	return cmd
}

func ticketTimelineCmd() *cli.Command {
	var ticketID string
	cmd := &cli.Command{
		Use:   "timeline",
		Short: "Show a ticket's whole story as one chronological stream",
		Long: `Interleave everything that happened to a ticket into a single stream
oldest first: lifecycle events, comments, and linked findings. The same stream
backs the ticket page in the dashboard.

Examples:
  bitwing ticket timeline -i BW-3
  bitwing ticket timeline -i BW-3 -o json`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if ticketID == "" {
				return fmt.Errorf("--id / -i is required\n  example: bitwing ticket timeline -i BW-3")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			assembled, err := l.TicketTimeline(cmd.Context(), ledger.TicketTimelineRequest{Ticket: ticketID})
			if err != nil {
				return err
			}
			entries := assembled.Entries
			switch format {
			case cliout.JSON:
				return cliout.EmitNDJSON(cmd.OutOrStdout(), entries)
			case cliout.Plain:
				for _, e := range entries {
					fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s\n", e.Kind, e.Actor, timelineLine(e))
				}
				return nil
			default:
				if len(entries) == 0 {
					fmt.Fprintf(cmd.OutOrStdout(), "no activity recorded for %s yet\n", assembled.Key)
					return nil
				}
				w := tabwriter.NewWriter(cmd.OutOrStdout(), 2, 4, 2, ' ', 0)
				fmt.Fprintln(w, "WHEN\tKIND\tACTOR\tWHAT")
				for _, e := range entries {
					fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", ago(e.At), e.Kind, e.Actor, timelineLine(e))
				}
				return w.Flush()
			}
		},
	}
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key (e.g. BW-3)", "", ""))
	return cmd
}

func timelineLine(e work.TimelineEntry) string {
	switch e.Kind {
	case work.TimelineEvent:
		var line string
		if e.Event.From != "" {
			line = fmt.Sprintf("%s %s -> %s", e.Event.Kind, e.Event.From, e.Event.To)
		} else {
			line = fmt.Sprintf("%s %s", e.Event.Kind, e.Event.To)
		}
		if e.Event.AuthorizedBy != "" {
			line += fmt.Sprintf(" (authorized by %s)", e.Event.AuthorizedBy)
		}
		return line
	case work.TimelineComment:
		return firstLine(e.Comment.Body)
	}
	return ""
}

func queueCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "queue",
		Short: "Show the ordered upcoming work line: now, next, then",
		Long: `The planned execution order as a single line across every pending
status (ready, in_flight). One rank spans both: order is rank,
then blockers, then priority, then drain-toward-done, then score, then age.
Explicit rank comes first (ascending, any status); then a ticket with open
blockers sinks below every workable one, whatever its priority (it stays listed,
and a rank lifts it back); then higher priority; then closer-to-done at equal
priority; then oldest first.
Triage tickets are not listed: work joins this line when it turns ready.

Among equal-priority ready tickets a computed score breaks the tie ahead of age:
a priority base, an effort bonus (smaller effort floats higher), a due-soon term,
and elevation from the priority of any tickets they block. The score is advisory
and never overrides a manual rank or priority; the SCORE column shows the total
and bitwing ticket show -i BW-n breaks it into its terms.

Set a rank with bitwing ticket edit -i BW-n --rank 3. Rank rides along as a
ticket moves between pending statuses and clears only when it leaves them (to
triage, done, or cancelled).

Bitwing publishes this order and spawns nothing. A lead agent or other caller
decides how work is performed.

Examples:
  bitwing ticket queue
  bitwing ticket queue -o json`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			queued, err := l.TicketQueue(cmd.Context(), ledger.TicketQueueRequest{})
			if err != nil {
				return err
			}
			tickets := queued.Tickets
			switch format {
			case cliout.JSON:
				return cliout.EmitNDJSON(cmd.OutOrStdout(), ticketIndex(tickets))
			case cliout.Plain:
				for _, t := range tickets {
					fmt.Fprintln(cmd.OutOrStdout(), t.Key)
				}
				return nil
			default:
				if len(tickets) == 0 {
					fmt.Fprintln(cmd.OutOrStdout(), "queue is empty; nothing in flight or ready")
					return nil
				}
				out := cmd.OutOrStdout()
				if n := overdueReadyCount(tickets, time.Now()); n > 0 {
					fmt.Fprintf(out, "%s %d overdue ready\n\n", cli.Red("⚑"), n)
				}
				w := tabwriter.NewWriter(out, 2, 4, 2, ' ', 0)
				fmt.Fprintln(w, "POS\tRANK\tID\tPRI\tEFF\tSCORE\tSTATUS\tTITLE")
				for i, t := range tickets {
					rank := "-"
					if t.Rank != nil {
						rank = fmt.Sprintf("%d", *t.Rank)
					}
					fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
						i+1, rank, t.Key, t.Priority, t.Effort, scoreTotal(t.Score), t.Status, t.Title)
				}
				if err := w.Flush(); err != nil {
					return err
				}
				return nil
			}
		},
	}
	return cmd
}

func overdueReadyCount(tickets []work.Ticket, now time.Time) int {
	n := 0
	for _, t := range tickets {
		if t.Status == work.StatusReady && t.Overdue(now) {
			n++
		}
	}
	return n
}
