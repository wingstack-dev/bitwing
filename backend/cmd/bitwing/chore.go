package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func choreCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "chore",
		Short: "Recurring and event-driven work contracts with durable runs",
		Long: `A chore records a standing obligation. Bitwing decides when it is due,
arbitrates one active run, and records the outcome. The caller decides how to
satisfy the prompt, resolve context, and use any eligible executor.

  add       register or edit a definition
  list      list every definition
  show      inspect one definition
  due       discover definitions ready to run
  claim     create or resume one active run
  runs      inspect run history
  outcome   discover the immutable delivery contract for one run
  deliver   atomically accept one versioned outcome envelope
  outcomes  inspect accepted outcome history`,
	}
	cmd.AddCommand(choreAddCmd(), choreListCmd(false), choreShowCmd(), choreListCmd(true),
		choreClaimCmd(), choreRunsCmd(), choreOutcomeDescribeCmd(),
		choreOutcomeDeliverCmd(), choreOutcomeHistoryCmd(), choreSchedulerCmd())
	return cmd
}

func choreOutcomeDescribeCmd() *cli.Command {
	var runID int64
	cmd := &cli.Command{
		Use:   "outcome",
		Short: "Describe the immutable outcome envelope expected by one run",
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
			resp, err := l.DescribeChoreOutcome(cmd.Context(), ledger.DescribeChoreOutcomeRequest{RunID: runID})
			if err != nil {
				return err
			}
			discovery := resp.Discovery
			if format == cliout.JSON {
				return cliout.EmitJSON(cmd.OutOrStdout(), discovery)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "run %d expects %s@%d -> %s; deliver with: %s\n",
				discovery.Run.ID, discovery.Run.Contract.Output.Schema,
				discovery.Run.Contract.Output.Version, discovery.Run.Contract.Output.Destination,
				discovery.Command)
			return nil
		},
	}
	cmd.Flags().Int64Var(&runID, "run", 0, cli.Flag(cli.Required, "Chore run ID", "positive integer", ""))
	_ = cmd.MarkFlagRequired("run")
	return cmd
}

func decodeChoreOutcome(raw []byte) (work.ChoreOutcomeEnvelope, error) {
	var envelope work.ChoreOutcomeEnvelope
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&envelope); err != nil {
		return work.ChoreOutcomeEnvelope{}, fmt.Errorf("parse chore outcome envelope: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return work.ChoreOutcomeEnvelope{}, errors.New("parse chore outcome envelope: multiple JSON values")
		}
		return work.ChoreOutcomeEnvelope{}, fmt.Errorf("parse chore outcome envelope: %w", err)
	}
	return envelope, nil
}

func choreOutcomeDeliverCmd() *cli.Command {
	var file string
	cmd := &cli.Command{
		Use:   "deliver",
		Short: "Atomically commit one versioned chore outcome envelope",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			raw, err := readInput(cmd, file)
			if err != nil {
				return err
			}
			envelope, err := decodeChoreOutcome(raw)
			if err != nil {
				return err
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			delivered, err := l.DeliverChoreOutcome(cmd.Context(), ledger.DeliverChoreOutcomeRequest{Envelope: envelope})
			if err != nil {
				return err
			}
			receipt := delivered.Receipt
			if format == cliout.JSON {
				return cliout.EmitJSON(cmd.OutOrStdout(), receipt)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "run %d %s -> %s", receipt.RunID, receipt.Outcome, receipt.Destination)
			if receipt.Ticket != "" {
				fmt.Fprintf(cmd.OutOrStdout(), " %s", receipt.Ticket)
			}
			if receipt.Replay {
				fmt.Fprint(cmd.OutOrStdout(), " (replay)")
			}
			fmt.Fprintln(cmd.OutOrStdout())
			return nil
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", cli.Flag(cli.Optional, "Read the outcome envelope from a file", "", "stdin"))
	return cmd
}

func choreOutcomeHistoryCmd() *cli.Command {
	var runID int64
	var name string
	cmd := &cli.Command{
		Use:   "outcomes",
		Short: "Inspect immutable chore outcome receipts",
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
			listed, err := l.ListChoreOutcomes(cmd.Context(), ledger.ListChoreOutcomesRequest{RunID: runID, Chore: name})
			if err != nil {
				return err
			}
			if format == cliout.JSON {
				if runID != 0 {
					return cliout.EmitNDJSON(cmd.OutOrStdout(), listed.Deliveries)
				}
				for _, delivery := range listed.Deliveries {
					r := delivery.Receipt
					if err := cliout.EmitJSON(cmd.OutOrStdout(), map[string]any{"run_id": r.RunID, "chore": r.Chore, "outcome": r.Outcome, "destination": r.Destination, "delivered_at": r.DeliveredAt, "reason": delivery.Envelope.Reason}); err != nil {
						return err
					}
				}
				return nil
			}
			for _, delivery := range listed.Deliveries {
				receipt := delivery.Receipt
				if format == cliout.Plain {
					fmt.Fprintln(cmd.OutOrStdout(), receipt.RunID)
					continue
				}
				fmt.Fprintf(cmd.OutOrStdout(), "#%d  %s  %s  %s", receipt.RunID, receipt.Chore, receipt.Outcome, receipt.Destination)
				if reason := delivery.Envelope.Reason; reason != "" {
					fmt.Fprintf(cmd.OutOrStdout(), "  %s", reason)
				}
				fmt.Fprintln(cmd.OutOrStdout())
			}
			return nil
		},
	}
	cmd.Flags().Int64Var(&runID, "run", 0, cli.Flag(cli.Optional, "One chore run ID", "positive integer", ""))
	cmd.Flags().StringVarP(&name, "name", "n", "", cli.Flag(cli.Optional, "Filter by chore", "", ""))
	cmd.MarkFlagsMutuallyExclusive("run", "name")
	return cmd
}

func choreAddCmd() *cli.Command {
	var name, executor, cadence, event, prompt string
	var outputSchema, destination, dedupStrategy, dedupScope, promotionMode string
	var retryBackoff, claimTimeout, escalationAudience string
	var policies, repositories, contextRefs, eligibleExecutors, evidenceKinds []string
	var outputVersion, promotionThreshold, retryAttempts, escalateAfter int
	var disabled, allowRemediation bool
	cmd := &cli.Command{
		Use:   "add",
		Short: "Register or update a chore contract",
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
			schedule := work.ChoreSchedule{Kind: work.ChoreScheduleInterval, Expression: cadence}
			if strings.TrimSpace(event) != "" {
				schedule = work.ChoreSchedule{Kind: work.ChoreScheduleEvent, Expression: event}
			}
			if len(eligibleExecutors) == 0 && strings.TrimSpace(executor) != "" {
				eligibleExecutors = []string{executor}
			}
			added, err := l.AddChore(cmd.Context(), ledger.AddChoreRequest{Chore: work.Chore{
				Name: name, Executor: executor, Cadence: cadence, Prompt: prompt,
				PolicyRefs: policies, Enabled: !disabled,
				Contract: work.ChoreContract{
					Version:  work.ChoreContractVersion,
					Schedule: schedule,
					Scope:    work.ChoreScope{Repositories: repositories, ContextRefs: contextRefs},
					Executor: work.ChoreExecutorPolicy{Eligible: eligibleExecutors, Preferred: executor},
					Output: work.ChoreOutputContract{
						Schema: outputSchema, Version: outputVersion,
						RequiredEvidence: evidenceKinds, Destination: destination,
					},
					Dedup:       work.ChoreDedupPolicy{Strategy: dedupStrategy, Scope: dedupScope},
					Promotion:   work.ChorePromotionPolicy{Mode: promotionMode, Threshold: promotionThreshold},
					Retry:       work.ChoreRetryPolicy{MaxAttempts: retryAttempts, Backoff: retryBackoff, ClaimTimeout: claimTimeout},
					Escalation:  work.ChoreEscalationPolicy{AfterAttempts: escalateAfter, Audience: escalationAudience},
					Remediation: work.ChoreRemediationPolicy{Allowed: allowRemediation},
				},
			}})
			if err != nil {
				return err
			}
			return emitChore(cmd, format, added.Chore)
		},
	}
	cmd.Flags().StringVarP(&name, "name", "n", "", cli.Flag(cli.Required, "Chore name (unique)", "", ""))
	cmd.Flags().StringVar(&executor, "executor", "", cli.Flag(cli.Required, "Preferred opaque executor profile", "", ""))
	cmd.Flags().StringVar(&cadence, "every", "", cli.Flag(cli.Optional, "Interval between recorded runs (exclusive with --event)", "7d, 12h, 1w", ""))
	cmd.Flags().StringVar(&event, "event", "", cli.Flag(cli.Optional, "Opaque event trigger (exclusive with --every)", "git.push, sentry.issue", ""))
	cmd.Flags().StringVarP(&prompt, "message", "m", "", cli.Flag(cli.Required, "Standing work prompt", "", ""))
	cmd.Flags().StringSliceVar(&repositories, "repo", nil, cli.Flag(cli.Optional, "Repository scope (repeatable)", "sparkwing, sample-api", ""))
	cmd.Flags().StringSliceVar(&contextRefs, "context", nil, cli.Flag(cli.Optional, "Opaque context source (repeatable)", "repo:architecture", ""))
	cmd.Flags().StringSliceVar(&eligibleExecutors, "eligible-executor", nil, cli.Flag(cli.Optional, "Eligible executor profile (repeatable)", "claude, codex, script", ""))
	cmd.Flags().StringSliceVar(&policies, "policy", nil, cli.Flag(cli.Optional, "Ordered policy reference (repeatable)", "repo:AGENTS.md, private:security", ""))
	cmd.Flags().StringVar(&outputSchema, "output-schema", "bitwing.findings", cli.Flag(cli.Optional, "Expected output schema name", "bitwing.findings", ""))
	cmd.Flags().IntVar(&outputVersion, "output-version", 1, cli.Flag(cli.Optional, "Expected output schema version", "positive integer", ""))
	cmd.Flags().StringSliceVar(&evidenceKinds, "evidence", nil, cli.Flag(cli.Optional, "Required evidence kind (repeatable)", "report, command_receipt", ""))
	cmd.Flags().StringVar(&destination, "result", work.ChoreResultFindings, cli.Flag(cli.Optional, "Result destination", "findings, report, ticket, none", ""))
	cmd.Flags().StringVar(&dedupStrategy, "dedup", "fingerprint", cli.Flag(cli.Optional, "Deduplication strategy", "fingerprint, none", ""))
	cmd.Flags().StringVar(&dedupScope, "dedup-scope", "source", cli.Flag(cli.Optional, "Opaque deduplication scope", "source, repository", ""))
	cmd.Flags().StringVar(&promotionMode, "promotion", "manual", cli.Flag(cli.Optional, "Finding promotion policy", "manual, threshold, never", ""))
	cmd.Flags().IntVar(&promotionThreshold, "promote-after", 0, cli.Flag(cli.Optional, "Consecutive observations required by threshold promotion", "positive integer", ""))
	cmd.Flags().IntVar(&retryAttempts, "retry-attempts", 1, cli.Flag(cli.Optional, "Maximum execution attempts", "positive integer", ""))
	cmd.Flags().StringVar(&retryBackoff, "retry-backoff", "", cli.Flag(cli.Optional, "Delay between attempts", "30m, 1h", ""))
	cmd.Flags().StringVar(&claimTimeout, "claim-timeout", "30m", cli.Flag(cli.Optional, "Time before an uncompleted scheduler claim is abandoned", "5m, 2h", ""))
	cmd.Flags().IntVar(&escalateAfter, "escalate-after", 1, cli.Flag(cli.Optional, "Attempt count that requires escalation", "positive integer", ""))
	cmd.Flags().StringVar(&escalationAudience, "escalate-to", "owner", cli.Flag(cli.Optional, "Opaque escalation audience", "owner, lead", ""))
	cmd.Flags().BoolVar(&allowRemediation, "allow-remediation", false, cli.Flag(cli.Optional, "Explicitly allow narrow automatic remediation", "", ""))
	cmd.Flags().BoolVar(&disabled, "disabled", false, cli.Flag(cli.Optional, "Register the chore turned off", "", ""))
	cmd.MarkFlagsMutuallyExclusive("every", "event")
	cmd.MarkFlagsOneRequired("every", "event")
	return cmd
}

func choreListCmd(due bool) *cli.Command {
	var executor string
	use, short := "list", "List recurring work definitions"
	if due {
		use, short = "due", "List enabled chores whose cadence has elapsed"
	}
	cmd := &cli.Command{
		Use:   use,
		Short: short,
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
			var chores []work.Chore
			if due {
				resp, err := l.DueChores(cmd.Context(), ledger.DueChoresRequest{Executor: executor})
				if err != nil {
					return err
				}
				chores = resp.Chores
			} else {
				resp, err := l.ListChores(cmd.Context(), ledger.ListChoresRequest{Executor: executor})
				if err != nil {
					return err
				}
				chores = resp.Chores
			}
			return emitChores(cmd, format, chores)
		},
	}
	cmd.Flags().StringVar(&executor, "executor", "", cli.Flag(cli.Optional, "Filter by executor profile", "", ""))
	return cmd
}

func choreShowCmd() *cli.Command {
	var name string
	cmd := &cli.Command{
		Use:   "show",
		Short: "Show one recurring work definition",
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
			shown, err := l.ShowChore(cmd.Context(), ledger.ShowChoreRequest{Name: name})
			if err != nil {
				return err
			}
			return emitChore(cmd, format, shown.Chore)
		},
	}
	cmd.Flags().StringVarP(&name, "name", "n", "", cli.Flag(cli.Required, "Chore name", "", ""))
	_ = cmd.MarkFlagRequired("name")
	return cmd
}

func choreClaimCmd() *cli.Command {
	var name, holder string
	cmd := &cli.Command{
		Use:   "claim",
		Short: "Atomically claim one due chore and create its run",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if strings.TrimSpace(holder) == "" {
				holder = holderFromEnv(actorName())
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			claimed, err := l.ClaimChore(cmd.Context(), ledger.ClaimChoreRequest{Name: name, Holder: holder})
			if err != nil {
				return err
			}
			return emitChoreRun(cmd, format, claimed.Run)
		},
	}
	cmd.Flags().StringVarP(&name, "name", "n", "", cli.Flag(cli.Required, "Due chore to claim", "", ""))
	cmd.Flags().StringVar(&holder, "holder", "", cli.Flag(cli.Optional, "Opaque execution identity", "", "$BITWING_HOLDER, then actor"))
	_ = cmd.MarkFlagRequired("name")
	return cmd
}

func choreRunsCmd() *cli.Command {
	var f work.ChoreRunPageFilter
	cmd := &cli.Command{
		Use:   "runs",
		Short: "List recent chore run summaries, newest first",
		Long:  "Lists 50 summaries by default. Continue with --page and the returned --snapshot. Read full run details with chore outcome --run ID and accepted evidence with chore outcomes --run ID.",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if f.Page < 1 || f.Limit < 1 || f.Limit > 200 || f.Snapshot < 0 {
				return errors.New("page must be positive, limit must be 1..200, and snapshot must be nonnegative")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			listed, err := l.ListChoreRuns(cmd.Context(), ledger.ListChoreRunsRequest{Filter: f})
			if err != nil {
				return err
			}
			page := listed.Page
			switch format {
			case cliout.JSON:
				if err := cliout.EmitNDJSON(cmd.OutOrStdout(), page.Runs); err != nil {
					return err
				}
				return json.NewEncoder(cmd.OutOrStdout()).Encode(struct {
					Kind     string `json:"kind"`
					Total    int    `json:"total"`
					Page     int    `json:"page"`
					Pages    int    `json:"pages"`
					Limit    int    `json:"limit"`
					Snapshot int64  `json:"snapshot"`
				}{"summary", page.Total, page.Page, page.Pages, page.Limit, page.Snapshot})
			case cliout.Plain:
				for _, run := range page.Runs {
					fmt.Fprintf(cmd.OutOrStdout(), "%d\t%s\t%s\t%s\n", run.ID, run.Chore, run.Status, run.Holder)
				}
			default:
				if len(page.Runs) == 0 {
					fmt.Fprintln(cmd.OutOrStdout(), "no chore runs recorded")
					return nil
				}
				for _, run := range page.Runs {
					fmt.Fprintf(cmd.OutOrStdout(), "#%d  %s  %s  %s\n", run.ID, cli.Cyan(run.Chore), run.Status, run.Holder)
				}
			}
			if format == cliout.Pretty {
				fmt.Fprintf(cmd.OutOrStdout(), "page %d/%d · %d runs · snapshot %d\n", page.Page, page.Pages, page.Total, page.Snapshot)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&f.Chore, "name", "n", "", cli.Flag(cli.Optional, "Filter by chore", "", ""))
	cmd.Flags().IntVar(&f.Page, "page", 1, cli.Flag(cli.Optional, "Page number", "positive integer", ""))
	cmd.Flags().IntVar(&f.Limit, "limit", 50, cli.Flag(cli.Optional, "Maximum summaries per page", "1..200", ""))
	cmd.Flags().Int64Var(&f.Snapshot, "snapshot", 0, cli.Flag(cli.Optional, "Upper run ID from a previous page", "nonnegative integer", ""))
	return cmd
}

func emitChore(cmd *cli.Command, format cliout.Format, r work.Chore) error {
	switch format {
	case cliout.JSON:
		return cliout.EmitJSON(cmd.OutOrStdout(), r)
	case cliout.Plain:
		fmt.Fprintln(cmd.OutOrStdout(), r.Name)
	default:
		fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", cli.Green("→"), choreLine(r))
	}
	return nil
}

func emitChores(cmd *cli.Command, format cliout.Format, chores []work.Chore) error {
	if format == cliout.JSON {
		for _, chore := range chores {
			if err := cliout.EmitJSON(cmd.OutOrStdout(), map[string]any{"name": chore.Name, "executor": chore.Executor, "enabled": chore.Enabled, "schedule": chore.Contract.Schedule, "repositories": chore.Contract.Scope.Repositories, "failing": chore.Failing(), "last_attempt": chore.LastAttempt}); err != nil {
				return err
			}
		}
		return nil
	}
	if len(chores) == 0 && format != cliout.Plain {
		fmt.Fprintln(cmd.OutOrStdout(), "no chores found")
		return nil
	}
	for _, r := range chores {
		if format == cliout.Plain {
			fmt.Fprintln(cmd.OutOrStdout(), r.Name)
		} else {
			fmt.Fprintln(cmd.OutOrStdout(), choreLine(r))
		}
	}
	return nil
}

// choreLine renders one chore definition. A failing chore carries its
// failure, so reading the definition never leaves a reader believing an
// obligation was met.
func choreLine(r work.Chore) string {
	name := r.Name
	if !r.Enabled {
		name += " (off)"
	}
	schedule := "every " + r.Contract.Schedule.Expression
	if r.Contract.Schedule.Kind == work.ChoreScheduleEvent {
		schedule = "on " + r.Contract.Schedule.Expression
	}
	repositories := strings.Join(r.Contract.Scope.Repositories, ",")
	if repositories == "" {
		repositories = "any repository"
	}
	if r.Failing() {
		return fmt.Sprintf("%s  %s  %s  %s  %s", name, r.Executor, schedule, repositories,
			cli.Red("failing since "+ago(*r.LastAttempt)))
	}
	return fmt.Sprintf("%s  %s  %s  %s", name, r.Executor, schedule, repositories)
}

func emitChoreRun(cmd *cli.Command, format cliout.Format, run work.ChoreRun) error {
	switch format {
	case cliout.JSON:
		return cliout.EmitJSON(cmd.OutOrStdout(), run)
	case cliout.Plain:
		fmt.Fprintln(cmd.OutOrStdout(), run.ID)
	default:
		fmt.Fprintf(cmd.OutOrStdout(), "%s run #%d  %s  %s\n", cli.Green("→"), run.ID, cli.Cyan(run.Chore), run.Status)
	}
	return nil
}
