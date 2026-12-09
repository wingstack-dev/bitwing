package main

import (
	"fmt"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func snoozeCmd(group, wake bool) *cli.Command {
	var key, until string
	entity, keyFlag, shortFlag := "ticket", "id", "i"
	if group {
		entity, keyFlag, shortFlag = "group", "group", "g"
	}
	verb, short := "snooze", "Hide this "+entity+" until a date, returning it to triage"
	if wake {
		verb, short = "wake", "Clear this "+entity+"'s own snooze"
	}
	cmd := &cli.Command{Use: verb, Short: short, Args: cli.NoArgs}
	if !wake {
		cmd.Long = `Snooze until local midnight on YYYY-MM-DD, or an explicit RFC3339 timestamp.
Due dates and membership stay unchanged. A group snooze quiets its descendants
in active views; explicit group detail keeps them visible with alarm-clock dates.
Built-in tickets and groups move to triage now and appear there when snooze ends.
Custom ticket workflows must already be in a nonterminal, unqueued state.`
	} else {
		cmd.Long = `Clear the record's own snooze without changing its status. An ancestor group's
later snooze still applies; wake that group to bring its descendants back early.`
	}
	cmd.RunE = func(cmd *cli.Command, _ []string) error {
		format, err := cliout.Resolve(cmd)
		if err != nil {
			return err
		}
		if key == "" {
			return fmt.Errorf("--%s is required", keyFlag)
		}
		var at *time.Time
		if !wake {
			if until == "" {
				return fmt.Errorf("--until is required (YYYY-MM-DD or RFC3339)")
			}
			parsed, err := work.ParseSnoozeUntil(until, time.Local)
			if err != nil {
				return err
			}
			at = &parsed
		}
		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		var record any
		var resultKey string
		var effective *time.Time
		var source string
		if group {
			snoozed, err := l.SnoozeGroup(cmd.Context(), ledger.SnoozeGroupRequest{Key: key, Until: at, Actor: commandActor(cmd)})
			if err != nil {
				return err
			}
			g := snoozed.Group
			record, resultKey, effective, source = g, g.Key, g.EffectiveSnoozedUntil, g.SnoozedByGroup
		} else {
			snoozed, err := l.SnoozeTicket(cmd.Context(), ledger.SnoozeTicketRequest{Key: key, Until: at, Actor: commandActor(cmd)})
			if err != nil {
				return err
			}
			t := snoozed.Ticket
			record, resultKey, effective, source = t, t.Key, t.EffectiveSnoozedUntil, t.SnoozedByGroup
		}
		if format == cliout.JSON {
			return cliout.EmitNDJSON(cmd.OutOrStdout(), []any{record})
		}
		if format == cliout.Plain {
			fmt.Fprintln(cmd.OutOrStdout(), resultKey)
			return nil
		}
		if effective == nil {
			fmt.Fprintf(cmd.OutOrStdout(), "%s is awake\n", resultKey)
		} else {
			fmt.Fprintf(cmd.OutOrStdout(), "%s ⏰ %s", resultKey, effective.In(time.Local).Format("2006-01-02 15:04 MST"))
			if source != "" {
				fmt.Fprintf(cmd.OutOrStdout(), " · snoozed by %s", source)
			}
			fmt.Fprintln(cmd.OutOrStdout())
		}
		return nil
	}
	cmd.Flags().StringVarP(&key, keyFlag, shortFlag, "", cli.Flag(cli.Required, entity+" key", "", ""))
	if !wake {
		cmd.Flags().StringVar(&until, "until", "", cli.Flag(cli.Required, "Wake date or timestamp", "YYYY-MM-DD or RFC3339", ""))
	}
	addAuthorFlag(cmd)
	return cmd
}

func snoozeMark(until *time.Time) string {
	if until == nil {
		return ""
	}
	return " ⏰ " + until.In(time.Local).Format(work.DateLayout)
}
