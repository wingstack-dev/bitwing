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

func groupCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "group",
		Short: "Collect related tickets with an independent group status",
		Long: `Groups are lightweight, nestable collections for related tickets.
Each ticket keeps its own lifecycle and delivery decisions. Group statuses are
manual: triage, ready, in_flight, done, or cancelled. Completion is separate.

A group is addressed with -g / --group. Its repository is a label: a child group
or a ticket may carry a different one, and 'group edit -r ""' clears it.

Examples:
  bitwing group create -t "feature x"
  bitwing group add -g G-2 -t BW-12 -t BW-13
  bitwing group tree`,
	}
	cmd.SetFlagErrorFunc(func(_ *cli.Command, err error) error {
		if strings.Contains(err.Error(), "shorthand flag: 'i'") {
			return fmt.Errorf("%w\n  groups are addressed with -g / --group, not -i\n  example: bitwing group show -g G-2 -o json", err)
		}
		return err
	})
	cmd.AddCommand(groupCreateCmd(), groupEditCmd(), groupAddCmd(), groupRmTicketCmd(),
		groupTreeCmd(), groupShowCmd(), groupStatusCmd(), snoozeCmd(true, false), snoozeCmd(true, true))
	return cmd
}

func groupCreateCmd() *cli.Command {
	var title, description, parent, repo string
	var labels []string
	cmd := &cli.Command{
		Use:   "create",
		Short: "Create a lightweight collection of related tickets",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if title == "" {
				return fmt.Errorf("--title / -t is required\n  example: bitwing group create -t \"feature x\"")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			resp, err := l.CreateGroup(cmd.Context(), ledger.CreateGroupRequest{
				Title: title, Description: description, Parent: parent, Repo: repo, Labels: labels,
			})
			if err != nil {
				return err
			}
			created := resp.Group
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), created)
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), created.Key)
			default:
				fmt.Fprintf(cmd.OutOrStdout(), "%s %s %s\n", cli.Green("created"), cli.Cyan(created.Key), created.Title)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&title, "title", "t", "", cli.Flag(cli.Required, "Group title", "", ""))
	cmd.Flags().StringVarP(&description, "description", "d", "", cli.Flag(cli.Optional, "What the group collects", "", ""))
	cmd.Flags().StringVarP(&parent, "parent", "p", "", cli.Flag(cli.Optional, "Parent group key", "", "root"))
	cmd.Flags().StringVarP(&repo, "repo", "r", "", cli.Flag(cli.Optional, "Repository this collection concerns (inherited from --parent when omitted)", "", ""))
	cmd.Flags().StringSliceVarP(&labels, "label", "l", nil, cli.Flag(cli.Optional, "Label (repeatable)", "", ""))
	return cmd
}

func groupEditCmd() *cli.Command {
	var groupKey, title, description, repo string
	var labels []string
	cmd := &cli.Command{
		Use:   "edit",
		Short: "Edit a group's title, description, repo, or labels",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if groupKey == "" {
				return fmt.Errorf("--group / -g is required\n  example: bitwing group edit -g G-2 -t \"new title\"")
			}
			req := ledger.EditGroupRequest{Group: groupKey}
			flags := cmd.Flags()
			if flags.Changed("title") {
				req.Title = &title
			}
			if flags.Changed("description") {
				req.Description = &description
			}
			if flags.Changed("repo") {
				req.Repo = &repo
			}
			if flags.Changed("label") {
				req.Labels = &labels
			}
			if req.Title == nil && req.Description == nil && req.Repo == nil && req.Labels == nil {
				return fmt.Errorf("nothing to edit: set at least one of -t, -d, -r, -l")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			resp, err := l.EditGroup(cmd.Context(), req)
			if err != nil {
				return err
			}
			updated := resp.Group
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), updated)
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), updated.Key)
			default:
				fmt.Fprintf(cmd.OutOrStdout(), "%s %s %s\n", cli.Green("edited"), cli.Cyan(updated.Key), updated.Title)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&groupKey, "group", "g", "", cli.Flag(cli.Required, "Group key", "", ""))
	cmd.Flags().StringVarP(&title, "title", "t", "", cli.Flag(cli.Optional, "New title", "", "unchanged"))
	cmd.Flags().StringVarP(&description, "description", "d", "", cli.Flag(cli.Optional, "New description", "", "unchanged"))
	cmd.Flags().StringVarP(&repo, "repo", "r", "", cli.Flag(cli.Optional, `New repository, or "" to clear it`, "", "unchanged"))
	cmd.Flags().StringSliceVarP(&labels, "label", "l", nil, cli.Flag(cli.Optional, "Label (repeatable, replaces the full set)", "", "unchanged"))
	return cmd
}

// groupMembership is what 'group add' and 'group rm-ticket' produce: the group
// the call touched and the canonical keys of the tickets it moved.
type groupMembership struct {
	Group   string   `json:"group,omitempty"`
	Tickets []string `json:"tickets"`
}

func groupAddCmd() *cli.Command {
	var groupKey string
	var tickets []string
	cmd := &cli.Command{
		Use:   "add",
		Short: "Add tickets to a group",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if groupKey == "" || len(tickets) == 0 {
				return fmt.Errorf("--group / -g and at least one --ticket / -t are required\n  example: bitwing group add -g G-2 -t BW-12")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			resp, err := l.AddGroupTickets(cmd.Context(), ledger.AddGroupTicketsRequest{
				Group: groupKey, Tickets: tickets, Actor: commandActor(cmd),
			})
			if err != nil {
				return err
			}
			added := groupMembership{Group: resp.Group, Tickets: resp.Tickets}
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), added)
			case cliout.Plain:
				for _, key := range added.Tickets {
					fmt.Fprintln(cmd.OutOrStdout(), key)
				}
			default:
				fmt.Fprintf(cmd.OutOrStdout(), "%s %d ticket(s) into %s\n", cli.Green("grouped"), len(added.Tickets), cli.Cyan(added.Group))
			}
			return nil
		},
	}
	addAuthorFlag(cmd)
	cmd.Flags().StringVarP(&groupKey, "group", "g", "", cli.Flag(cli.Required, "Group key", "", ""))
	cmd.Flags().StringArrayVarP(&tickets, "ticket", "t", nil, cli.Flag(cli.Required, "Ticket key (repeatable)", "", ""))
	return cmd
}

func groupRmTicketCmd() *cli.Command {
	var ticket string
	cmd := &cli.Command{
		Use:   "rm-ticket",
		Short: "Remove a ticket from its group",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if ticket == "" {
				return fmt.Errorf("--ticket / -t is required")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			resp, err := l.RemoveGroupTicket(cmd.Context(), ledger.RemoveGroupTicketRequest{
				Ticket: ticket, Actor: commandActor(cmd),
			})
			if err != nil {
				return err
			}
			removed := groupMembership{Tickets: []string{resp.Ticket}}
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), removed)
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), removed.Tickets[0])
			default:
				fmt.Fprintf(cmd.OutOrStdout(), "%s %s ungrouped\n", cli.Green("→"), removed.Tickets[0])
			}
			return nil
		},
	}
	addAuthorFlag(cmd)
	cmd.Flags().StringVarP(&ticket, "ticket", "t", "", cli.Flag(cli.Required, "Ticket key", "", ""))
	return cmd
}

func printGroupNode(w io.Writer, n work.GroupNode, prefix string) {
	status := n.Status
	if n.Status == work.GroupCancelled {
		status = cli.Yellow(status)
	}
	labels := ""
	if len(n.Labels) > 0 {
		labels = " [" + strings.Join(n.Labels, ",") + "]"
	}
	completion := ""
	if len(n.Tickets) > 0 || len(n.Groups) > 0 {
		if n.Complete {
			completion = ", " + cli.Green("complete")
		} else {
			completion = ", in progress"
		}
	}
	fmt.Fprintf(w, "%s%s %s%s (%s%s)%s\n", prefix, cli.Cyan(n.Key), n.Title, labels, status, completion, snoozeMark(n.EffectiveSnoozedUntil))
	childPrefix := prefix + "  "
	for _, t := range n.Tickets {
		fmt.Fprintf(w, "%s%s %s %s %s\n", childPrefix, t.Key, t.Priority, t.Status, t.Title+snoozeMark(t.EffectiveSnoozedUntil))
	}
	for _, child := range n.Groups {
		printGroupNode(w, child, childPrefix)
	}
}

func groupTreeCmd() *cli.Command {
	var groupKey, snooze string
	var all bool
	cmd := &cli.Command{
		Use:   "tree",
		Short: "Show the group tree",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if groupKey != "" && cmd.Flags().Changed("snooze") {
				return fmt.Errorf("--snooze filters root listings; use group show for all members of one group")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			resp, err := l.ListGroups(cmd.Context(), ledger.ListGroupsRequest{
				Group: groupKey, IncludeCancelled: all, Snooze: snooze,
			})
			if err != nil {
				return err
			}
			nodes := resp.Nodes
			switch format {
			case cliout.JSON:
				return cliout.EmitNDJSON(cmd.OutOrStdout(), groupIndex(nodes))
			case cliout.Plain:
				for _, node := range nodes {
					fmt.Fprintln(cmd.OutOrStdout(), node.Key)
				}
			default:
				for _, node := range nodes {
					printGroupNode(cmd.OutOrStdout(), node, "")
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&groupKey, "group", "g", "", cli.Flag(cli.Optional, "Show only this subtree", "", "all roots"))
	cmd.Flags().StringVar(&snooze, "snooze", "active", cli.Flag(cli.Optional, "Snooze visibility for root listings", "active|all|snoozed", "active"))
	cmd.Flags().BoolVarP(&all, "all", "a", false, cli.Flag(cli.Optional, "Include cancelled groups", "", "hidden"))
	return cmd
}

func groupIndex(nodes []work.GroupNode) []work.GroupNode {
	out := make([]work.GroupNode, len(nodes))
	for i, node := range nodes {
		node.Description = ""
		node.Tickets = ticketIndex(node.Tickets)
		node.Groups = groupIndex(node.Groups)
		out[i] = node
	}
	return out
}

func groupShowCmd() *cli.Command {
	var groupKey string
	cmd := &cli.Command{
		Use:   "show",
		Short: "Show one group with its tickets and children",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			if groupKey == "" {
				return fmt.Errorf("--group / -g is required")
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
			resp, err := l.ShowGroup(cmd.Context(), ledger.ShowGroupRequest{Group: groupKey})
			if err != nil {
				return err
			}
			node := resp.Node
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), node)
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), node.Key)
			default:
				if node.Description != "" {
					fmt.Fprintf(cmd.OutOrStdout(), "%s\n\n", node.Description)
				}
				printGroupNode(cmd.OutOrStdout(), node, "")
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&groupKey, "group", "g", "", cli.Flag(cli.Required, "Group key", "", ""))
	return cmd
}

func groupStatusCmd() *cli.Command {
	var groupKey, status string
	description := "Set a group status independently of its tickets"
	cmd := &cli.Command{
		Use:   "status",
		Short: description,
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			if groupKey == "" {
				return fmt.Errorf("--group / -g is required")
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
			resp, err := l.SetGroupStatus(cmd.Context(), ledger.SetGroupStatusRequest{Group: groupKey, Status: status})
			if err != nil {
				return err
			}
			group := resp.Group
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), group)
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), group.Key)
			default:
				fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", group.Key, group.Status)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&groupKey, "group", "g", "", cli.Flag(cli.Required, "Group key", "", ""))
	cmd.Flags().StringVarP(&status, "status", "s", "", cli.Flag(cli.Required, "Group status", strings.Join(work.GroupStatuses, "|"), ""))
	return cmd
}
