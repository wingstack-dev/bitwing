package ledger

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func groupTicketFixture(t *testing.T, l *Local, title string) work.Ticket {
	t.Helper()
	created, err := l.Store().CreateTicket(context.Background(), work.Ticket{Title: title, Body: "## Summary\nA ticket.\n"})
	if err != nil {
		t.Fatal(err)
	}
	return created
}

func groupFixture(t *testing.T, l *Local, req CreateGroupRequest) work.Group {
	t.Helper()
	resp, err := l.CreateGroup(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return resp.Group
}

func groupJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestCreateGroupInheritsTheParentRepoAndRecordsTheParentKey(t *testing.T) {
	local := openLocal(t)
	parent := groupFixture(t, local, CreateGroupRequest{Title: "platform", Repo: "bitwing", Labels: []string{"infra"}})
	child := groupFixture(t, local, CreateGroupRequest{Title: "http", Parent: parent.Key})

	if child.Repo != "bitwing" {
		t.Errorf("child repo = %q, want the parent's", child.Repo)
	}
	if child.ParentKey != parent.Key {
		t.Errorf("child parent = %q, want %q", child.ParentKey, parent.Key)
	}
	if parent.Status != work.GroupTriage {
		t.Errorf("new group status = %q, want %q", parent.Status, work.GroupTriage)
	}
}

func TestCreateGroupRejectsABlankTitleAndAnUnparseableParent(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)

	if _, err := local.CreateGroup(ctx, CreateGroupRequest{Title: "   "}); KindOf(err) != KindInvalid {
		t.Errorf("blank title: %v (%s)", err, KindOf(err))
	}
	if _, err := local.CreateGroup(ctx, CreateGroupRequest{Title: "x", Parent: "nonsense"}); KindOf(err) != KindInvalid {
		t.Errorf("unparseable parent: %v (%s)", err, KindOf(err))
	}
	if _, err := local.CreateGroup(ctx, CreateGroupRequest{Title: "x", Parent: "G-99"}); err == nil {
		t.Error("missing parent was accepted")
	}
}

func TestShowGroupReturnsItsTicketsAndChildGroups(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	parent := groupFixture(t, local, CreateGroupRequest{Title: "platform"})
	child := groupFixture(t, local, CreateGroupRequest{Title: "http", Parent: parent.Key})
	ticket := groupTicketFixture(t, local, "wire the client")
	if _, err := local.AddGroupTickets(ctx, AddGroupTicketsRequest{Group: parent.Key, Tickets: []string{ticket.Key}}); err != nil {
		t.Fatal(err)
	}

	resp, err := local.ShowGroup(ctx, ShowGroupRequest{Group: parent.Key})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Node.Tickets) != 1 || resp.Node.Tickets[0].Key != ticket.Key {
		t.Errorf("tickets = %+v, want %s", resp.Node.Tickets, ticket.Key)
	}
	if len(resp.Node.Groups) != 1 || resp.Node.Groups[0].Key != child.Key {
		t.Errorf("children = %+v, want %s", resp.Node.Groups, child.Key)
	}
	if resp.Node.Complete {
		t.Error("a group holding an open ticket reported complete")
	}
}

func TestShowGroupSeparatesAnUnparseableKeyFromAMissingGroup(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)

	if _, err := local.ShowGroup(ctx, ShowGroupRequest{Group: "not-a-key"}); KindOf(err) != KindInvalid {
		t.Errorf("unparseable key: %v (%s)", err, KindOf(err))
	}
	if _, err := local.ShowGroup(ctx, ShowGroupRequest{Group: "G-99"}); KindOf(err) != KindGroupNotFound {
		t.Errorf("missing group: %v (%s)", err, KindOf(err))
	}
}

func TestListGroupsReturnsEveryRootOrOneSubtree(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	first := groupFixture(t, local, CreateGroupRequest{Title: "first"})
	second := groupFixture(t, local, CreateGroupRequest{Title: "second"})
	groupFixture(t, local, CreateGroupRequest{Title: "nested", Parent: first.Key})

	roots, err := local.ListGroups(ctx, ListGroupsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(roots.Nodes) != 2 {
		t.Fatalf("roots = %d, want the 2 top-level groups", len(roots.Nodes))
	}

	subtree, err := local.ListGroups(ctx, ListGroupsRequest{Group: second.Key})
	if err != nil {
		t.Fatal(err)
	}
	if len(subtree.Nodes) != 1 || subtree.Nodes[0].Key != second.Key {
		t.Fatalf("subtree = %+v, want just %s", subtree.Nodes, second.Key)
	}
}

func TestListGroupsHidesCancelledRootsUnlessAsked(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	group := groupFixture(t, local, CreateGroupRequest{Title: "shelved"})
	if _, err := local.SetGroupStatus(ctx, SetGroupStatusRequest{Group: group.Key, Status: work.GroupCancelled}); err != nil {
		t.Fatal(err)
	}

	visible, err := local.ListGroups(ctx, ListGroupsRequest{})
	if err != nil || len(visible.Nodes) != 0 {
		t.Fatalf("nodes = %+v err = %v, want the cancelled root hidden", visible.Nodes, err)
	}
	all, err := local.ListGroups(ctx, ListGroupsRequest{IncludeCancelled: true})
	if err != nil || len(all.Nodes) != 1 {
		t.Fatalf("nodes = %+v err = %v, want the cancelled root", all.Nodes, err)
	}
}

func TestListGroupsRejectsAnUnknownSnoozeFilter(t *testing.T) {
	local := openLocal(t)
	_, err := local.ListGroups(context.Background(), ListGroupsRequest{Snooze: "sometimes"})
	if KindOf(err) != KindInvalid {
		t.Fatalf("got %v (%s), want invalid", err, KindOf(err))
	}
}

func TestEditGroupWritesSetFieldsAndLeavesTheRest(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	group := groupFixture(t, local, CreateGroupRequest{Title: "feature x", Repo: "bitwing", Labels: []string{"old"}})

	title, labels := "feature y", []string{"a", "b"}
	edited, err := local.EditGroup(ctx, EditGroupRequest{Group: group.Key, Title: &title, Labels: &labels})
	if err != nil {
		t.Fatal(err)
	}
	if edited.Group.Title != title || edited.Group.Repo != "bitwing" {
		t.Errorf("edited = %+v, want the unset repo untouched", edited.Group)
	}
	if len(edited.Group.Labels) != 2 || edited.Group.Labels[0] != "a" {
		t.Errorf("labels = %v, want the whole set replaced", edited.Group.Labels)
	}

	blank := ""
	cleared, err := local.EditGroup(ctx, EditGroupRequest{Group: group.Key, Repo: &blank})
	if err != nil {
		t.Fatal(err)
	}
	if cleared.Group.Repo != "" {
		t.Errorf("repo = %q, want a pointer to the empty string to clear it", cleared.Group.Repo)
	}
}

func TestEditGroupRejectsABlankTitleAndAMissingGroup(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	group := groupFixture(t, local, CreateGroupRequest{Title: "feature x"})

	blank := " "
	if _, err := local.EditGroup(ctx, EditGroupRequest{Group: group.Key, Title: &blank}); err == nil {
		t.Error("a blank title was accepted")
	}
	title := "x"
	if _, err := local.EditGroup(ctx, EditGroupRequest{Group: "G-99", Title: &title}); KindOf(err) != KindGroupNotFound {
		t.Error("editing a missing group was not reported as not found")
	}
}

// An unset field and a field cleared to "" are both absent from the Go zero
// value, so only the pointer keeps them apart once the request is JSON.
func TestEditGroupOverHTTPKeepsAnUnsetFieldApartFromAClearedOne(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	unchanged := groupFixture(t, local, CreateGroupRequest{Title: "unset", Repo: "bitwing"})
	emptied := groupFixture(t, local, CreateGroupRequest{Title: "cleared", Repo: "bitwing"})
	client := clientFor(t, local, ServerOptions{}, "test")

	title := "renamed"
	viaClient, err := client.EditGroup(ctx, EditGroupRequest{Group: unchanged.Key, Title: &title})
	if err != nil {
		t.Fatal(err)
	}
	if viaClient.Group.Repo != "bitwing" {
		t.Errorf("repo = %q, want a nil Repo to leave it alone over the wire", viaClient.Group.Repo)
	}

	blank := ""
	if _, err := client.EditGroup(ctx, EditGroupRequest{Group: emptied.Key, Repo: &blank}); err != nil {
		t.Fatal(err)
	}
	locally, err := local.ShowGroup(ctx, ShowGroupRequest{Group: emptied.Key})
	if err != nil {
		t.Fatal(err)
	}
	if locally.Node.Repo != "" {
		t.Errorf("repo = %q, want a pointer to \"\" to clear it over the wire", locally.Node.Repo)
	}
}

// The rendered JSON is the contract, not the Go value: work.Group drops its
// numeric id, so the client's struct differs from the local one by design.
func TestShowGroupRendersTheSameJSONOverHTTPAsLocally(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	group := groupFixture(t, local, CreateGroupRequest{Title: "platform", Repo: "bitwing", Labels: []string{"infra"}})
	ticket := groupTicketFixture(t, local, "wire the client")
	if _, err := local.AddGroupTickets(ctx, AddGroupTicketsRequest{Group: group.Key, Tickets: []string{ticket.Key}}); err != nil {
		t.Fatal(err)
	}
	client := clientFor(t, local, ServerOptions{}, "test")

	want, err := local.ShowGroup(ctx, ShowGroupRequest{Group: group.Key})
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.ShowGroup(ctx, ShowGroupRequest{Group: group.Key})
	if err != nil {
		t.Fatal(err)
	}
	if groupJSON(t, got.Node) != groupJSON(t, want.Node) {
		t.Fatalf("client rendered\n%s\nlocal rendered\n%s", groupJSON(t, got.Node), groupJSON(t, want.Node))
	}
}

func TestSetGroupStatusMovesTheGroupAloneAndRejectsAnUnknownStatus(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	group := groupFixture(t, local, CreateGroupRequest{Title: "feature x"})
	ticket := groupTicketFixture(t, local, "still open")
	if _, err := local.AddGroupTickets(ctx, AddGroupTicketsRequest{Group: group.Key, Tickets: []string{ticket.Key}}); err != nil {
		t.Fatal(err)
	}

	resp, err := local.SetGroupStatus(ctx, SetGroupStatusRequest{Group: group.Key, Status: work.GroupDone})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Group.Status != work.GroupDone {
		t.Errorf("status = %q, want %q", resp.Group.Status, work.GroupDone)
	}
	moved, err := local.Store().GetTicket(ctx, ticket.ID)
	if err != nil || moved.Status != ticket.Status {
		t.Errorf("member status = %+v err = %v, want the ticket untouched", moved.Status, err)
	}
	if _, err := local.SetGroupStatus(ctx, SetGroupStatusRequest{Group: group.Key, Status: "open"}); err == nil {
		t.Error("an unknown group status was accepted")
	}
}

func TestAddGroupTicketsCanonicalizesEveryAcceptedKeySpelling(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	group := groupFixture(t, local, CreateGroupRequest{Title: "feature x"})
	first := groupTicketFixture(t, local, "first")
	second := groupTicketFixture(t, local, "second")

	resp, err := local.AddGroupTickets(ctx, AddGroupTicketsRequest{
		Group: group.Key, Tickets: []string{"1", second.Key}, Actor: "tester",
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Group != group.Key {
		t.Errorf("group = %q, want %q", resp.Group, group.Key)
	}
	if len(resp.Tickets) != 2 || resp.Tickets[0] != first.Key || resp.Tickets[1] != second.Key {
		t.Errorf("tickets = %v, want [%s %s] in the order named", resp.Tickets, first.Key, second.Key)
	}
	filed, err := local.Store().GetTicket(ctx, first.ID)
	if err != nil || filed.Group != group.Key {
		t.Errorf("ticket group = %q err = %v, want %q", filed.Group, err, group.Key)
	}
}

// The resolve loop and the membership write are one operation, so a bad key
// late in the list must leave the earlier tickets where they were.
func TestAddGroupTicketsMovesNothingWhenOneKeyDoesNotResolve(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	group := groupFixture(t, local, CreateGroupRequest{Title: "feature x"})
	ticket := groupTicketFixture(t, local, "first")

	_, err := local.AddGroupTickets(ctx, AddGroupTicketsRequest{Group: group.Key, Tickets: []string{ticket.Key, "nonsense"}})
	if KindOf(err) != KindInvalid {
		t.Fatalf("got %v (%s), want invalid", err, KindOf(err))
	}
	untouched, err := local.Store().GetTicket(ctx, ticket.ID)
	if err != nil || untouched.Group != "" {
		t.Fatalf("ticket group = %q err = %v, want it still ungrouped", untouched.Group, err)
	}
}

func TestAddGroupTicketsReportsAMissingGroupOrTicket(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	group := groupFixture(t, local, CreateGroupRequest{Title: "feature x"})
	ticket := groupTicketFixture(t, local, "first")

	if _, err := local.AddGroupTickets(ctx, AddGroupTicketsRequest{Group: "G-99", Tickets: []string{ticket.Key}}); KindOf(err) != KindGroupNotFound {
		t.Errorf("missing group was not reported as not found")
	}
	if _, err := local.AddGroupTickets(ctx, AddGroupTicketsRequest{Group: group.Key, Tickets: []string{"BW-4242"}}); KindOf(err) != KindTicketNotFound {
		t.Errorf("missing ticket was not reported as not found")
	}
}

func TestRemoveGroupTicketDetachesAndAcceptsAnAlreadyUngroupedTicket(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	group := groupFixture(t, local, CreateGroupRequest{Title: "feature x"})
	ticket := groupTicketFixture(t, local, "first")
	if _, err := local.AddGroupTickets(ctx, AddGroupTicketsRequest{Group: group.Key, Tickets: []string{ticket.Key}}); err != nil {
		t.Fatal(err)
	}

	resp, err := local.RemoveGroupTicket(ctx, RemoveGroupTicketRequest{Ticket: "1", Actor: "tester"})
	if err != nil || resp.Ticket != ticket.Key {
		t.Fatalf("removed = %q err = %v, want %s", resp.Ticket, err, ticket.Key)
	}
	detached, err := local.Store().GetTicket(ctx, ticket.ID)
	if err != nil || detached.Group != "" {
		t.Fatalf("ticket group = %q err = %v, want it ungrouped", detached.Group, err)
	}
	if _, err := local.RemoveGroupTicket(ctx, RemoveGroupTicketRequest{Ticket: ticket.Key}); err != nil {
		t.Fatalf("removing an ungrouped ticket failed: %v", err)
	}
}

func TestRemoveGroupTicketSeparatesAnUnparseableKeyFromAMissingTicket(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)

	if _, err := local.RemoveGroupTicket(ctx, RemoveGroupTicketRequest{Ticket: "nonsense"}); KindOf(err) != KindInvalid {
		t.Errorf("unparseable key was not reported as invalid")
	}
	if _, err := local.RemoveGroupTicket(ctx, RemoveGroupTicketRequest{Ticket: "BW-4242"}); KindOf(err) != KindTicketNotFound {
		t.Errorf("missing ticket was not reported as not found")
	}
}

func TestAddGroupTicketsOverHTTPAnswersTheSameAsLocally(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	group := groupFixture(t, local, CreateGroupRequest{Title: "feature x"})
	first := groupTicketFixture(t, local, "first")
	second := groupTicketFixture(t, local, "second")
	client := clientFor(t, local, ServerOptions{}, "test")

	want, err := local.AddGroupTickets(ctx, AddGroupTicketsRequest{Group: group.Key, Tickets: []string{first.Key}, Actor: "tester"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.AddGroupTickets(ctx, AddGroupTicketsRequest{Group: group.Key, Tickets: []string{second.Key}, Actor: "tester"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Group != want.Group || len(got.Tickets) != 1 || got.Tickets[0] != second.Key {
		t.Fatalf("client answered %+v, local %+v", got, want)
	}
}
