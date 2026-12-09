package main

import (
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// activityListDefaultLimit is lifted by --limit 0.
const activityListDefaultLimit = 50

func activityCmd() *cli.Command {
	cmd := &cli.Command{
		Use:     "activity",
		Aliases: []string{"act", "activities", "feed"},
		Short:   "The single activity-log spine for durable work",
		Long: `The activity log is one chronological feed of durable ticket events and
one-off logged actions that leave an artifact outside the ticket lifecycle.

It is the LOGGED tier of the tracking standard. Lifecycle events are read from
their source, never copied; only one-off actions are stored here. A one-off tied
to a ticket also surfaces on that ticket's timeline.

Examples:
  bitwing tools activity add -m "flipped agent-alder to sonnet for mechanical work" -k config
  bitwing tools activity add -m "patched the worktree node_modules symlink" -k fix -i BW-12
  bitwing tools activity list -a agent-birch --since 24h
  bitwing tools activity list -k group
  bitwing tools activity show -i A-3`,
	}
	cmd.AddCommand(activityAddCmd(), activityListCmd(), activityShowCmd())
	return cmd
}

func activityAddCmd() *cli.Command {
	var message, kind, ticket, group, commit, standard string
	cmd := &cli.Command{
		Use:   "add",
		Short: "Record a one-off activity entry",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			a := work.Activity{
				Message:  message,
				Kind:     kind,
				Actor:    commandActor(cmd),
				Ticket:   ticket,
				Group:    group,
				Commit:   commit,
				Standard: standard,
			}
			s, err := openLocalStore(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = s.Close() }()
			rec, err := s.RecordActivity(cmd.Context(), a)
			if err != nil {
				return err
			}
			return emitActivity(cmd, format, rec, "logged")
		},
	}
	addAuthorFlag(cmd)
	cmd.Flags().StringVarP(&message, "message", "m", "", cli.Flag(cli.Required, "What happened", "", ""))
	cmd.Flags().StringVarP(&kind, "kind", "k", "", cli.Flag(cli.Optional, "Activity kind", strings.Join(work.ActivityKinds, ", "), work.ActivityOther))
	cmd.Flags().StringVarP(&ticket, "ticket", "i", "", cli.Flag(cli.Optional, "Ticket this action concerned", "", ""))
	cmd.Flags().StringVar(&group, "group", "", cli.Flag(cli.Optional, "Group this action concerned", "", ""))
	cmd.Flags().StringVar(&commit, "commit", "", cli.Flag(cli.Optional, "Commit this action produced", "", ""))
	cmd.Flags().StringVar(&standard, "standard", "", cli.Flag(cli.Optional, "Standard this action concerned", "", ""))
	return cmd
}

func activityListCmd() *cli.Command {
	var f work.ActivityFilter
	var since string
	cmd := &cli.Command{
		Use:   "list",
		Short: "List the activity log, newest first",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if f.Kind != "" {
				valid := append(slices.Clone(work.ActivityKinds), work.EventGroup)
				for _, k := range splitCSVFlag(f.Kind) {
					if !slices.Contains(valid, strings.ToLower(k)) {
						return fmt.Errorf("invalid kind %q: must be one of %s", k, strings.Join(valid, ", "))
					}
				}
			}
			if since != "" {
				d, err := time.ParseDuration(since)
				if err != nil {
					return fmt.Errorf("invalid --since %q: want a duration like 10m, 2h, 24h", since)
				}
				t := time.Now().Add(-d)
				f.Since = &t
			}
			s, err := openLocalStore(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = s.Close() }()
			entries, err := s.ActivityLog(cmd.Context(), f)
			if err != nil {
				return err
			}
			switch format {
			case cliout.JSON:
				for _, entry := range entries {
					if err := cliout.EmitJSON(cmd.OutOrStdout(), map[string]any{"ref": activityPlainRef(entry), "kind": entry.Kind, "actor": entry.Actor, "summary": activitySummary(entry)}); err != nil {
						return err
					}
				}
				return nil
			case cliout.Plain:
				for _, e := range entries {
					fmt.Fprintln(cmd.OutOrStdout(), activityPlainRef(e))
				}
				return nil
			default:
				if len(entries) == 0 {
					fmt.Fprintln(cmd.OutOrStdout(), "no activity matches; log some: bitwing tools activity add -m \"...\"")
					return nil
				}
				w := tabwriter.NewWriter(cmd.OutOrStdout(), 2, 4, 2, ' ', 0)
				fmt.Fprintln(w, "REF\tKIND\tACTOR\tWHAT")
				for _, e := range entries {
					fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", activityPlainRef(e), e.Kind, e.Actor, activitySummary(e))
				}
				return w.Flush()
			}
		},
	}
	cmd.Flags().StringVarP(&f.Kind, "kind", "k", "", cli.Flag(cli.Optional, "Filter by kind", "", ""))
	cmd.Flags().StringVarP(&f.Actor, "actor", "a", "", cli.Flag(cli.Optional, "Filter by actor", "", ""))
	cmd.Flags().StringVarP(&f.Ticket, "ticket", "i", "", cli.Flag(cli.Optional, "Filter to one ticket", "", ""))
	cmd.Flags().StringVarP(&f.Query, "search", "q", "", cli.Flag(cli.Optional, "Plaintext search; -term excludes", "", ""))
	cmd.Flags().StringVar(&since, "since", "", cli.Flag(cli.Optional, "Only entries newer than a duration ago (e.g. 10m, 24h)", "", ""))
	cmd.Flags().IntVar(&f.Limit, "limit", activityListDefaultLimit, cli.Flag(cli.Optional, "Cap entries returned; 0 lifts the cap", "", "50"))
	return cmd
}

func activityShowCmd() *cli.Command {
	var id string
	cmd := &cli.Command{
		Use:   "show",
		Short: "Show one logged activity entry",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if id == "" {
				return fmt.Errorf("--id / -i is required\n  example: bitwing tools activity show -i A-1")
			}
			numID, err := work.ParseActivityKey(id)
			if err != nil {
				return err
			}
			s, err := openLocalStore(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = s.Close() }()
			a, err := s.GetActivity(cmd.Context(), numID)
			if err != nil {
				return err
			}
			if format == cliout.JSON {
				return cliout.EmitJSON(cmd.OutOrStdout(), a)
			}
			fmt.Fprint(cmd.OutOrStdout(), renderActivity(a))
			return nil
		},
	}
	cmd.Flags().StringVarP(&id, "id", "i", "", cli.Flag(cli.Required, "Activity key", "", ""))
	return cmd
}

func emitActivity(cmd *cli.Command, format cliout.Format, a work.Activity, verb string) error {
	switch format {
	case cliout.JSON:
		return cliout.EmitJSON(cmd.OutOrStdout(), a)
	case cliout.Plain:
		fmt.Fprintln(cmd.OutOrStdout(), a.Key)
		return nil
	default:
		fmt.Fprintf(cmd.OutOrStdout(), "%s %s [%s] %s\n", cli.Green(verb), cli.Cyan(a.Key), a.Kind, firstLine(a.Message))
		return nil
	}
}

func renderActivity(a work.Activity) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %s\n", cli.Cyan(a.Key), a.Kind)
	if a.Actor != "" {
		fmt.Fprintf(&b, "by %s\n", a.Actor)
	}
	fmt.Fprintf(&b, "\n%s\n", a.Message)
	for _, link := range []struct{ label, val string }{
		{"Ticket", a.Ticket}, {"Group", a.Group}, {"Commit", a.Commit}, {"Standard", a.Standard},
	} {
		if link.val != "" {
			fmt.Fprintf(&b, "\n%s: %s", link.label, link.val)
		}
	}
	fmt.Fprintln(&b)
	return b.String()
}

func activityPlainRef(e work.ActivityEntry) string {
	if e.Source == work.ActivitySourceAction && e.Activity != nil {
		return e.Activity.Key
	}
	return e.Ticket
}

func activitySummary(e work.ActivityEntry) string {
	if e.Source == work.ActivitySourceAction && e.Activity != nil {
		return firstLine(e.Activity.Message)
	}
	if e.Event == nil {
		return ""
	}
	switch e.Event.Kind {
	case work.EventGroup:
		if e.Event.To == "" {
			return fmt.Sprintf("%s left group %s", e.Ticket, e.Event.From)
		}
		return fmt.Sprintf("%s grouped into %s", e.Ticket, e.Event.To)
	}
	return e.Event.Kind
}
