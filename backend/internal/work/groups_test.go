package work

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestGroupCollectionTreeAndMembership(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	root, err := s.CreateGroup(ctx, Group{Title: "initiative", Repo: "bitwing", Labels: []string{"theme"}})
	if err != nil {
		t.Fatal(err)
	}
	if root.Key != "G-1" || root.Status != GroupTriage {
		t.Fatalf("root = %+v", root)
	}
	child, err := s.CreateGroup(ctx, Group{Title: "slice", ParentID: root.ID})
	if err != nil {
		t.Fatal(err)
	}
	if child.Repo != "bitwing" || child.ParentKey != root.Key {
		t.Fatalf("child = %+v", child)
	}
	cross, err := s.CreateGroup(ctx, Group{Title: "other repo", ParentID: root.ID, Repo: "sparkwing"})
	if err != nil {
		t.Fatalf("child carrying its own repository should be accepted: %v", err)
	}
	if cross.Repo != "sparkwing" {
		t.Fatalf("cross = %+v, want its own repository kept", cross)
	}

	ticket, err := s.CreateTicket(ctx, Ticket{Title: "member", Repo: "sparkwing"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddTicketToGroup(ctx, child.ID, ticket.ID, "tester"); err != nil {
		t.Fatal(err)
	}
	group, err := s.TicketGroup(ctx, ticket.ID)
	if err != nil || group.ID != child.ID {
		t.Fatalf("ticket group = %+v, %v", group, err)
	}
	tree, err := s.GroupTree(ctx, root.ID, false)
	if err != nil || len(tree.Groups) != 2 || len(tree.Groups[0].Tickets) != 1 {
		t.Fatalf("tree = %+v, %v", tree, err)
	}
	chain, err := s.GroupChain(ctx, child.ID)
	if err != nil || len(chain) != 2 || chain[0].ID != root.ID || chain[1].ID != child.ID {
		t.Fatalf("chain = %+v, %v", chain, err)
	}
	if err := s.RemoveTicketFromGroup(ctx, ticket.ID, "tester"); err != nil {
		t.Fatal(err)
	}
	if group, err := s.TicketGroup(ctx, ticket.ID); err != nil || group.ID != 0 {
		t.Fatalf("group after removal = %+v, %v", group, err)
	}
}

func TestUpdateGroup(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	parent, err := s.CreateGroup(ctx, Group{Title: "initiative", Repo: "bitwing"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := s.CreateGroup(ctx, Group{Title: "slice", ParentID: parent.ID, Labels: []string{"old"}})
	if err != nil {
		t.Fatal(err)
	}

	title, description := "renamed", "what it collects"
	labels := []string{" Theme ", "UX", ""}
	updated, err := s.UpdateGroup(ctx, child.ID, GroupUpdate{Title: &title, Description: &description, Labels: &labels})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Title != "renamed" || updated.Description != "what it collects" {
		t.Fatalf("updated = %+v", updated)
	}
	if len(updated.Labels) != 2 || updated.Labels[0] != "theme" || updated.Labels[1] != "ux" {
		t.Errorf("labels = %v, want normalized [theme ux] replacing [old]", updated.Labels)
	}
	if updated.Repo != "bitwing" || updated.Status != GroupTriage {
		t.Errorf("untouched fields changed: %+v", updated)
	}
	if updated.UpdatedAt.Before(child.UpdatedAt) {
		t.Errorf("updated_at = %v, want at or after %v", updated.UpdatedAt, child.UpdatedAt)
	}

	empty := "  "
	if _, err := s.UpdateGroup(ctx, child.ID, GroupUpdate{Title: &empty}); err == nil {
		t.Error("blank title should be rejected")
	}
	other := "sparkwing"
	moved, err := s.UpdateGroup(ctx, child.ID, GroupUpdate{Repo: &other})
	if err != nil || moved.Repo != "sparkwing" {
		t.Errorf("child repo = %q, %v, want sparkwing kept independently of the parent", moved.Repo, err)
	}
	cleared := ""
	if unpinned, err := s.UpdateGroup(ctx, child.ID, GroupUpdate{Repo: &cleared}); err != nil || unpinned.Repo != "" {
		t.Errorf("cleared repo = %q, %v, want an empty repository", unpinned.Repo, err)
	}

	replacement := []string{"only"}
	if _, err := s.db.ExecContext(ctx, `UPDATE groups SET updated_at = '2000-01-01T00:00:00Z' WHERE id = ?`, child.ID); err != nil {
		t.Fatal(err)
	}
	updated, err = s.UpdateGroup(ctx, child.ID, GroupUpdate{Labels: &replacement})
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Labels) != 1 || updated.Labels[0] != "only" {
		t.Errorf("labels = %v, want the full set replaced with [only]", updated.Labels)
	}
	if updated.Title != "renamed" {
		t.Errorf("title = %q, want the earlier edit preserved", updated.Title)
	}
	if !updated.UpdatedAt.After(parseTime("2000-01-01T00:00:00Z")) {
		t.Errorf("labels-only edit did not advance updated_at: %v", updated.UpdatedAt)
	}

	if _, err := s.UpdateGroup(ctx, 99, GroupUpdate{Title: &title}); err == nil {
		t.Error("unknown group should be rejected")
	}
}

func TestUpdateGroupRollsBackFieldsWhenLabelsFail(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	group, err := s.CreateGroup(ctx, Group{Title: "before", Description: "original", Labels: []string{"kept"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `CREATE TRIGGER reject_group_label BEFORE INSERT ON group_labels BEGIN SELECT RAISE(ABORT, 'label rejected'); END`); err != nil {
		t.Fatal(err)
	}
	title, description, status := "after", "changed", GroupDone
	labels := []string{"replacement"}
	if _, err := s.UpdateGroup(ctx, group.ID, GroupUpdate{Title: &title, Description: &description, Status: &status, Labels: &labels}); err == nil {
		t.Fatal("group update succeeded despite rejected label insert")
	}
	unchanged, err := s.GetGroup(ctx, group.ID)
	if err != nil {
		t.Fatal(err)
	}
	if unchanged.Title != group.Title || unchanged.Description != group.Description || unchanged.Status != group.Status || !slices.Equal(unchanged.Labels, group.Labels) {
		t.Fatalf("partial group update escaped rollback: before=%+v after=%+v", group, unchanged)
	}
}

func TestCreateGroupRollsBackWhenLabelsFail(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if _, err := s.db.ExecContext(ctx, `CREATE TRIGGER reject_group_label BEFORE INSERT ON group_labels BEGIN SELECT RAISE(ABORT, 'label rejected'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateGroup(ctx, Group{Title: "not created", Labels: []string{"rejected"}}); err == nil {
		t.Fatal("group creation succeeded despite rejected label insert")
	}
	groups, err := s.ListGroups(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 0 {
		t.Fatalf("failed creation left groups behind: %+v", groups)
	}
}

func TestCancelledCollectionPreservesTicketsAndHidesTree(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	group, err := s.CreateGroup(ctx, Group{Title: "temporary"})
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "member"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddTicketToGroup(ctx, group.ID, ticket.ID, "tester"); err != nil {
		t.Fatal(err)
	}
	cancelled, err := s.UpdateGroup(ctx, group.ID, GroupUpdate{Status: groupStatusPointer(GroupCancelled)})
	if err != nil || cancelled.Status != GroupCancelled {
		t.Fatalf("cancelled = %+v, %v", cancelled, err)
	}
	if member, err := s.TicketGroup(ctx, ticket.ID); err != nil || member.ID != group.ID {
		t.Fatalf("ticket group after cancellation = %+v, %v", member, err)
	}
	if roots, err := s.GroupRoots(ctx, GroupFilter{}); err != nil || len(roots) != 0 {
		t.Fatalf("visible roots = %+v, %v", roots, err)
	}
	if roots, err := s.GroupRoots(ctx, GroupFilter{IncludeCancelled: true}); err != nil || len(roots) != 1 {
		t.Fatalf("all roots = %+v, %v", roots, err)
	}
}

func TestGroupMembershipAndCancellationRollBackWithEvents(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	group, err := s.CreateGroup(ctx, Group{Title: "atomic"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.CreateTicket(ctx, Ticket{Title: "first"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateTicket(ctx, Ticket{Title: "second"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `CREATE TRIGGER reject_group_event BEFORE INSERT ON ticket_events
		WHEN NEW.kind = 'group' BEGIN SELECT RAISE(ABORT, 'event rejected'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateGroupTickets(ctx, group.ID, []int64{first.ID, second.ID}, nil, "tester"); err == nil {
		t.Fatal("membership update succeeded despite rejected event")
	}
	for _, ticket := range []Ticket{first, second} {
		membership, err := s.TicketGroup(ctx, ticket.ID)
		if err != nil || membership.ID != 0 {
			t.Fatalf("failed membership update changed %s: group=%+v err=%v", ticket.Key, membership, err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `DROP TRIGGER reject_group_event`); err != nil {
		t.Fatal(err)
	}
	if err := s.AddTicketToGroup(ctx, group.ID, first.ID, "tester"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `CREATE TRIGGER reject_group_event BEFORE INSERT ON ticket_events
		WHEN NEW.kind = 'group' BEGIN SELECT RAISE(ABORT, 'event rejected'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateGroup(ctx, group.ID, GroupUpdate{Status: groupStatusPointer(GroupCancelled)}); err != nil {
		t.Fatal(err)
	}
	membership, err := s.TicketGroup(ctx, first.ID)
	if err != nil || membership.ID != group.ID {
		t.Fatalf("status edit changed membership: %+v, %v", membership, err)
	}
}

func TestGroupStatusPreservesChildren(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	parent, err := s.CreateGroup(ctx, Group{Title: "parent"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := s.CreateGroup(ctx, Group{Title: "child", ParentID: parent.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateGroup(ctx, parent.ID, GroupUpdate{Status: groupStatusPointer(GroupCancelled)}); err != nil {
		t.Fatal(err)
	}
	child, err = s.GetGroup(ctx, child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if child.ParentID != parent.ID || child.ParentKey != parent.Key || child.Status != GroupTriage {
		t.Fatalf("child after parent cancellation = %+v", child)
	}
	roots, err := s.GroupRoots(ctx, GroupFilter{})
	if err != nil || len(roots) != 0 {
		t.Fatalf("visible roots = %+v, err = %v", roots, err)
	}
}

func TestParseGroupKey(t *testing.T) {
	for _, in := range []string{"G-3", "g-3", "3"} {
		if id, err := ParseGroupKey(in); err != nil || id != 3 {
			t.Errorf("ParseGroupKey(%q) = %d, %v", in, id, err)
		}
	}
	for _, in := range []string{"", "G-", "x", "G-0"} {
		if _, err := ParseGroupKey(in); err == nil {
			t.Errorf("ParseGroupKey(%q) succeeded, want error", in)
		}
	}
}

func TestCreateTicketInGroupFilesTheTicketAndRecordsTheEvent(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	group, err := s.CreateGroup(ctx, Group{Title: "audit", Repo: "bitwing"})
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicketInGroup(ctx, Ticket{Title: "member", Repo: "sparkwing"}, group.ID, "tester")
	if err != nil {
		t.Fatal(err)
	}
	if ticket.Group != group.Key {
		t.Errorf("group = %q, want %q", ticket.Group, group.Key)
	}
	if ticket.Repo != "sparkwing" {
		t.Errorf("repo = %q, want the ticket to keep its own repo", ticket.Repo)
	}
	tickets, err := s.GroupTickets(ctx, group.ID)
	if err != nil || len(tickets) != 1 || tickets[0].ID != ticket.ID {
		t.Fatalf("group tickets = %+v, %v", tickets, err)
	}
	events, err := s.ListTicketEvents(ctx, ticket.ID)
	if err != nil || len(events) != 1 {
		t.Fatalf("events = %+v, %v", events, err)
	}
	if events[0].Kind != EventGroup || events[0].From != "" || events[0].To != group.Key || events[0].Actor != "tester" {
		t.Errorf("event = %+v, want an empty-to-%s group event by tester", events[0], group.Key)
	}
}

func TestCreateTicketInGroupRefusesBeforeCreatingTheTicket(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if _, err := s.CreateTicketInGroup(ctx, Ticket{Title: "orphan"}, 9, "tester"); err == nil {
		t.Fatal("expected an error for a group that does not exist")
	} else if !strings.Contains(err.Error(), "G-9 not found") {
		t.Errorf("error = %v, want it to name G-9", err)
	}
	tickets, err := s.ListTickets(ctx, TicketFilter{All: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(tickets) != 0 {
		t.Errorf("tickets = %+v, want none created by the refused call", tickets)
	}

	cancelled, err := s.CreateGroup(ctx, Group{Title: "closed"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateGroup(ctx, cancelled.ID, GroupUpdate{Status: groupStatusPointer(GroupCancelled)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTicketInGroup(ctx, Ticket{Title: "late"}, cancelled.ID, "tester"); err != nil {
		t.Fatal(err)
	}
	tickets, err = s.ListTickets(ctx, TicketFilter{All: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(tickets) != 1 {
		t.Errorf("tickets = %+v, want ticket added to cancelled group", tickets)
	}
}

func groupStatusPointer(status string) *string { return &status }

func TestGroupTreeListsTicketsWithoutBodies(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	group, err := s.CreateGroup(ctx, Group{Title: "initiative"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTicketInGroup(ctx, Ticket{Title: "member", Body: "## Summary\nthe whole markdown body"}, group.ID, "tester"); err != nil {
		t.Fatal(err)
	}

	node, err := s.GroupTree(ctx, group.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(node.Tickets) != 1 {
		t.Fatalf("tickets = %+v, want one member", node.Tickets)
	}
	member := node.Tickets[0]
	if member.Body != "" {
		t.Errorf("tree ticket body = %q, want the tree to name members, not quote them", member.Body)
	}
	if member.WorkflowMeta == nil {
		t.Error("tree ticket workflow metadata = nil, want the field the completion indicator is computed from")
	}
	if member.Key == "" || member.Title != "member" || member.Status == "" {
		t.Errorf("tree ticket = %+v, want its id, title and status kept", member)
	}
}

func TestListTicketsByGroupReachesDescendantGroups(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	root, err := s.CreateGroup(ctx, Group{Title: "initiative"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := s.CreateGroup(ctx, Group{Title: "slice", ParentID: root.ID})
	if err != nil {
		t.Fatal(err)
	}
	grandchild, err := s.CreateGroup(ctx, Group{Title: "detail", ParentID: child.ID})
	if err != nil {
		t.Fatal(err)
	}
	sibling, err := s.CreateGroup(ctx, Group{Title: "unrelated"})
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, seed := range []struct {
		title string
		group int64
	}{{"at the root", root.ID}, {"one down", child.ID}, {"two down", grandchild.ID}} {
		ticket, err := s.CreateTicketInGroup(ctx, Ticket{Title: seed.title}, seed.group, "tester")
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, ticket.Key)
	}
	if _, err := s.CreateTicketInGroup(ctx, Ticket{Title: "elsewhere"}, sibling.ID, "tester"); err != nil {
		t.Fatal(err)
	}

	tickets, err := s.ListTickets(ctx, TicketFilter{Group: root.Key, All: true, Snooze: SnoozeAll})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, ticket := range tickets {
		got = append(got, ticket.Key)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("tickets in %s = %v, want every descendant ticket %v", root.Key, got, want)
	}
}
