package work

import (
	"testing"
	"time"
)

func TestGroupTicketActivityIncludesCommentsAndEvents(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	group, err := s.CreateGroup(ctx, Group{Title: "Activity"})
	if err != nil {
		t.Fatal(err)
	}
	tickets := []Ticket{}
	baseline := "2026-01-01T00:00:00Z"
	for _, title := range []string{"comment only", "event only", "no additional activity"} {
		ticket, err := s.CreateTicketInGroup(ctx, Ticket{Title: title}, group.ID, "tester")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE tickets SET updated_at=? WHERE id=?`, baseline, ticket.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE ticket_events SET created_at=? WHERE ticket_id=?`, "2025-12-31T00:00:00Z", ticket.ID); err != nil {
			t.Fatal(err)
		}
		tickets = append(tickets, ticket)
	}
	comment, err := s.AddComment(ctx, tickets[0].ID, "commenter", "Latest discussion")
	if err != nil {
		t.Fatal(err)
	}
	if err := recordEventWith(ctx, s.db, tickets[1].ID, EventTurn, TurnAgent, TurnOwner, "owner", ""); err != nil {
		t.Fatal(err)
	}
	eventAt := "2026-12-01T00:00:00Z"
	if _, err := s.db.ExecContext(ctx, `UPDATE ticket_events SET created_at=? WHERE ticket_id=? AND kind=?`, eventAt, tickets[1].ID, EventTurn); err != nil {
		t.Fatal(err)
	}
	// safety: later insertion order must not supersede a newer activity timestamp.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO ticket_comments(ticket_id,author,body,created_at) VALUES(?,?,?,?)`, tickets[0].ID, "backfill", "Older discussion", baseline); err != nil {
		t.Fatal(err)
	}
	members, err := s.GroupTickets(ctx, group.ID)
	if err != nil {
		t.Fatal(err)
	}
	expected := []time.Time{comment.CreatedAt, parseTime(eventAt), parseTime(baseline)}
	for i, member := range members {
		if member.LastActivityAt == nil || !member.LastActivityAt.Equal(expected[i]) {
			t.Fatalf("member %d activity=%v want=%v", i, member.LastActivityAt, expected[i])
		}
		if !member.UpdatedAt.Equal(parseTime(baseline)) {
			t.Fatalf("read changed update timestamp: %+v", member)
		}
	}
	tree, err := s.GroupTree(ctx, group.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	roots, err := s.GroupRoots(ctx, GroupFilter{IncludeCancelled: true, Snooze: SnoozeAll})
	if err != nil {
		t.Fatal(err)
	}
	for i := range members {
		for _, result := range []Ticket{tree.Tickets[i], roots[0].Tickets[i]} {
			if result.LastActivityAt == nil || !result.LastActivityAt.Equal(*members[i].LastActivityAt) {
				t.Fatalf("group read mismatch: %+v", result)
			}
		}
	}
	single, err := s.GetTicket(ctx, tickets[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if single.LastActivityAt != nil || !single.UpdatedAt.Equal(parseTime(baseline)) {
		t.Fatalf("activity leaked into ordinary read or mutated ticket: %+v", single)
	}
	listed, err := s.ListTickets(ctx, TicketFilter{All: true, Snooze: SnoozeAll})
	if err != nil {
		t.Fatal(err)
	}
	for _, ticket := range listed {
		if ticket.LastActivityAt != nil {
			t.Fatalf("group enrichment leaked into list: %+v", ticket)
		}
	}
}
