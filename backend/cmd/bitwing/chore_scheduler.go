package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func choreSchedulerCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "scheduler",
		Short: "Claim chore contracts from a replaceable local scheduler",
		Long: `The scheduler boundary records liveness, expires abandoned claims, and
returns at most one immutable run contract. It does not invoke an agent, interpret
a prompt, or remediate a failure. A caller-owned executable calls run or event
and decides what to do with the returned JSON. Whoever owns that executable
also schedules it, for example with a Sparkwing schedule in their own
repository; Bitwing installs no timer.`,
	}
	cmd.AddCommand(choreSchedulerRunCmd(), choreSchedulerEventCmd(), choreSchedulerFailCmd(), choreSchedulerHeartbeatCmd(),
		choreSchedulerStatusCmd())
	return cmd
}

func choreSchedulerFailCmd() *cli.Command {
	var runID int64
	var holder, reason, rawAt string
	cmd := &cli.Command{
		Use:   "fail",
		Short: "Release one failed attempt for policy-controlled scheduler retry",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			at, err := schedulerAt(rawAt)
			if err != nil {
				return err
			}
			s, err := openLocalStore(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = s.Close() }()
			recovery, err := s.FailScheduledChore(cmd.Context(), runID, schedulerHolder(holder), reason, at)
			if err != nil {
				return err
			}
			if format == cliout.JSON {
				return cliout.EmitJSON(cmd.OutOrStdout(), recovery)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "run %d could_not_run; retry after %s\n", recovery.RunID,
				recovery.RetryAfter.Format(time.RFC3339))
			return nil
		},
	}
	cmd.Flags().Int64Var(&runID, "run", 0, cli.Flag(cli.Required, "Scheduler run ID", "positive integer", ""))
	cmd.Flags().StringVar(&holder, "holder", "", cli.Flag(cli.Optional, "Opaque scheduler identity", "local-cron", "$BITWING_HOLDER, then actor"))
	cmd.Flags().StringVar(&reason, "reason", "", cli.Flag(cli.Required, "Stable failure explanation", "provider unavailable", ""))
	cmd.Flags().StringVar(&rawAt, "at", "", cli.Flag(cli.Optional, "Failure time (RFC3339; defaults to now)", "2026-08-06T12:00:00Z", "now"))
	_ = cmd.MarkFlagRequired("run")
	_ = cmd.MarkFlagRequired("reason")
	return cmd
}

func schedulerAt(raw string) (time.Time, error) {
	if strings.TrimSpace(raw) == "" {
		return time.Now().UTC(), nil
	}
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid --at: %w", err)
	}
	return at.UTC(), nil
}

func schedulerHolder(raw string) string {
	if strings.TrimSpace(raw) != "" {
		return strings.TrimSpace(raw)
	}
	return holderFromEnv(actorName())
}

func schedulerStaleAfter(raw string) (time.Duration, error) {
	if strings.TrimSpace(raw) == "" {
		return work.DefaultChoreSchedulerStaleAfter, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid --stale-after %q: want a positive duration", raw)
	}
	return d, nil
}

func emitSchedulerResult(cmd *cli.Command, format cliout.Format, result work.ChoreSchedulerResult) error {
	if format == cliout.JSON {
		return cliout.EmitJSON(cmd.OutOrStdout(), result)
	}
	if format == cliout.Plain {
		if result.Claim != nil {
			fmt.Fprintln(cmd.OutOrStdout(), result.Claim.Run.ID)
		} else {
			fmt.Fprintln(cmd.OutOrStdout(), result.Outcome)
		}
		return nil
	}
	if result.Claim == nil {
		fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", result.Outcome, result.Heartbeat.Reason)
	} else {
		fmt.Fprintf(cmd.OutOrStdout(), "%s run #%d  %s  attempt %d/%d\n", cli.Green("→"),
			result.Claim.Run.ID, cli.Cyan(result.Claim.Run.Chore), result.Claim.Attempt, result.Claim.MaxAttempts)
	}
	return nil
}

func choreSchedulerRunCmd() *cli.Command {
	var holder, adapterID, staleRaw, rawAt string
	cmd := &cli.Command{
		Use:   "run",
		Short: "Expire abandoned claims and atomically return at most one due interval contract",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			at, err := schedulerAt(rawAt)
			if err != nil {
				return err
			}
			staleAfter, err := schedulerStaleAfter(staleRaw)
			if err != nil {
				return err
			}
			s, err := openLocalStore(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = s.Close() }()
			result, err := s.ClaimNextScheduledChore(cmd.Context(), schedulerHolder(holder), adapterID, staleAfter, at)
			if err != nil {
				return err
			}
			return emitSchedulerResult(cmd, format, result)
		},
	}
	cmd.Flags().StringVar(&holder, "holder", "", cli.Flag(cli.Optional, "Opaque scheduler identity", "local-cron", "$BITWING_HOLDER, then actor"))
	cmd.Flags().StringVar(&adapterID, "adapter-id", "default", cli.Flag(cli.Optional, "Stable identity for this scheduler adapter", "nightly", "default"))
	cmd.Flags().StringVar(&staleRaw, "stale-after", work.DefaultChoreSchedulerStaleAfter.String(), cli.Flag(cli.Optional, "Time without a heartbeat before this adapter is stale", "15m, 2h", work.DefaultChoreSchedulerStaleAfter.String()))
	cmd.Flags().StringVar(&rawAt, "at", "", cli.Flag(cli.Optional, "Evaluation time (RFC3339; defaults to now)", "2026-08-06T12:00:00Z", "now"))
	return cmd
}

func choreSchedulerEventCmd() *cli.Command {
	var event, key, holder, adapterID, staleRaw, rawAt string
	cmd := &cli.Command{
		Use:   "event",
		Short: "Idempotently deliver one event to an eligible chore contract",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			at, err := schedulerAt(rawAt)
			if err != nil {
				return err
			}
			staleAfter, err := schedulerStaleAfter(staleRaw)
			if err != nil {
				return err
			}
			s, err := openLocalStore(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = s.Close() }()
			result, err := s.DeliverScheduledChoreEvent(cmd.Context(), event, key, schedulerHolder(holder), adapterID, staleAfter, at)
			if err != nil {
				return err
			}
			return emitSchedulerResult(cmd, format, result)
		},
	}
	cmd.Flags().StringVar(&event, "event", "", cli.Flag(cli.Required, "Opaque event name", "sentry.issue", ""))
	cmd.Flags().StringVar(&key, "key", "", cli.Flag(cli.Required, "Caller idempotency key", "webhook-delivery-id", ""))
	cmd.Flags().StringVar(&holder, "holder", "", cli.Flag(cli.Optional, "Opaque scheduler identity", "sentry-hook", "$BITWING_HOLDER, then actor"))
	cmd.Flags().StringVar(&adapterID, "adapter-id", "default", cli.Flag(cli.Optional, "Stable identity for this event adapter", "sentry-hook", "default"))
	cmd.Flags().StringVar(&staleRaw, "stale-after", work.DefaultChoreSchedulerStaleAfter.String(), cli.Flag(cli.Optional, "Time without a heartbeat before this adapter is stale", "15m, 2h", work.DefaultChoreSchedulerStaleAfter.String()))
	cmd.Flags().StringVar(&rawAt, "at", "", cli.Flag(cli.Optional, "Delivery time (RFC3339; defaults to now)", "2026-08-06T12:00:00Z", "now"))
	_ = cmd.MarkFlagRequired("event")
	_ = cmd.MarkFlagRequired("key")
	return cmd
}

func choreSchedulerHeartbeatCmd() *cli.Command {
	var adapterID, staleRaw, outcome, reason, rawAt string
	cmd := &cli.Command{
		Use:   "heartbeat",
		Short: "Record adapter liveness or a visible inability to run",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			at, err := schedulerAt(rawAt)
			if err != nil {
				return err
			}
			staleAfter, err := schedulerStaleAfter(staleRaw)
			if err != nil {
				return err
			}
			s, err := openLocalStore(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = s.Close() }()
			heartbeat, err := s.RecordChoreSchedulerHeartbeat(cmd.Context(), adapterID, staleAfter, outcome, reason, at)
			if err != nil {
				return err
			}
			if format == cliout.JSON {
				return cliout.EmitJSON(cmd.OutOrStdout(), heartbeat)
			}
			fmt.Fprintln(cmd.OutOrStdout(), heartbeat.Outcome)
			return nil
		},
	}
	cmd.Flags().StringVar(&adapterID, "adapter-id", "default", cli.Flag(cli.Optional, "Stable scheduler adapter identity", "nightly", "default"))
	cmd.Flags().StringVar(&staleRaw, "stale-after", work.DefaultChoreSchedulerStaleAfter.String(), cli.Flag(cli.Optional, "Time without a heartbeat before this adapter is stale", "15m, 2h", work.DefaultChoreSchedulerStaleAfter.String()))
	cmd.Flags().StringVar(&outcome, "outcome", "healthy", cli.Flag(cli.Optional, "Scheduler observation", "healthy, could_not_run", "healthy"))
	cmd.Flags().StringVar(&reason, "reason", "", cli.Flag(cli.Optional, "Required explanation for could_not_run", "executable missing", ""))
	cmd.Flags().StringVar(&rawAt, "at", "", cli.Flag(cli.Optional, "Observation time (RFC3339; defaults to now)", "2026-08-06T12:00:00Z", "now"))
	return cmd
}

func choreSchedulerStatusCmd() *cli.Command {
	var adapterID, rawAt string
	cmd := &cli.Command{
		Use:   "status",
		Short: "Show the last durable scheduler observation",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			s, err := openLocalStore(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = s.Close() }()
			at, err := schedulerAt(rawAt)
			if err != nil {
				return err
			}
			statuses, err := s.ChoreSchedulerStatuses(cmd.Context(), at)
			if err != nil {
				return err
			}
			if strings.TrimSpace(adapterID) != "" {
				filtered := make([]work.ChoreSchedulerStatus, 0, 1)
				for _, status := range statuses {
					if status.AdapterID == adapterID {
						filtered = append(filtered, status)
					}
				}
				if len(filtered) == 0 {
					filtered = append(filtered, work.ChoreSchedulerStatus{
						AdapterID: adapterID,
						State:     work.ChoreSchedulerAbsent, StaleAfter: work.DefaultChoreSchedulerStaleAfter.String(),
					})
				}
				statuses = filtered
			}
			if format == cliout.JSON {
				return cliout.EmitNDJSON(cmd.OutOrStdout(), statuses)
			}
			for _, status := range statuses {
				fmt.Fprintf(cmd.OutOrStdout(), "%s  %s", status.AdapterID, status.State)
				if status.LastOutcome != "" {
					fmt.Fprintf(cmd.OutOrStdout(), "  %s", status.LastOutcome)
				}
				if status.LastHeartbeat != nil {
					fmt.Fprintf(cmd.OutOrStdout(), "  %s", status.LastHeartbeat.Format(time.RFC3339))
				}
				if status.Reason != "" {
					fmt.Fprintf(cmd.OutOrStdout(), "  %s", status.Reason)
				}
				fmt.Fprintln(cmd.OutOrStdout())
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&adapterID, "adapter-id", "", cli.Flag(cli.Optional, "Filter one scheduler adapter", "nightly", "all adapters"))
	cmd.Flags().StringVar(&rawAt, "at", "", cli.Flag(cli.Optional, "Evaluation time (RFC3339; defaults to now)", "2026-08-06T12:00:00Z", "now"))
	return cmd
}
