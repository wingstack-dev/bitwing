package work

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func futureSnoozeTime() time.Time { return time.Now().UTC().Add(24 * time.Hour) }
func snoozeFixture(t *testing.T, s *Store) (Group, Group, Ticket) {
	t.Helper()
	ctx := t.Context()
	root, err := s.CreateGroup(ctx, Group{Title: "Parent", Labels: []string{"keep"}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := s.CreateGroup(ctx, Group{Title: "Child", ParentID: root.ID})
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicketInGroup(ctx, Ticket{Title: "Work", Status: StatusReady}, child.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	return root, child, ticket
}

func TestSnoozeInheritanceExpiryAndGroupDetails(t *testing.T) {
	s := openTestStore(t)
	root, child, ticket := snoozeFixture(t, s)
	ctx := t.Context()
	until := futureSnoozeTime()
	if _, err := s.SnoozeGroup(ctx, root.ID, SnoozeUpdate{Until: &until}); err != nil {
		t.Fatal(err)
	}
	hidden, err := s.GetTicket(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if hidden.Status != StatusReady || hidden.SnoozedUntil != nil || hidden.EffectiveSnoozedUntil == nil || !hidden.EffectiveSnoozedUntil.Equal(until) || hidden.SnoozedByGroup != root.Key {
		t.Fatalf("inheritance: %+v", hidden)
	}
	for _, f := range []TicketFilter{{}, {All: true}, {Group: child.Key}} {
		tickets, err := s.ListTickets(ctx, f)
		if err != nil || len(tickets) != 0 {
			t.Fatalf("active list: %+v %v", tickets, err)
		}
	}
	if queue, err := s.Queue(ctx); err != nil || len(queue) != 0 {
		t.Fatalf("queue: %+v %v", queue, err)
	}
	roots, err := s.GroupRoots(ctx, GroupFilter{IncludeCancelled: true})
	if err != nil || len(roots) != 0 {
		t.Fatalf("active groups: %+v %v", roots, err)
	}
	tree, err := s.GroupTree(ctx, root.ID, true)
	if err != nil || tree.Complete || len(tree.Groups) != 1 || len(tree.Groups[0].Tickets) != 1 {
		t.Fatalf("detail lost hidden work: %+v %v", tree, err)
	}
	earlier := until.Add(-time.Nanosecond)
	if _, err := s.SnoozeTicket(ctx, ticket.ID, SnoozeUpdate{Until: &earlier, Actor: "test"}); err != nil {
		t.Fatal(err)
	}
	hidden, err = s.GetTicket(ctx, ticket.ID)
	if err != nil || hidden.SnoozedByGroup != root.Key || !hidden.EffectiveSnoozedUntil.Equal(until) {
		t.Fatalf("nanosecond maximum: %+v %v", hidden, err)
	}
	at := until.Add(-time.Nanosecond)
	tickets, err := s.listTicketsAt(ctx, TicketFilter{Snooze: SnoozeOnly}, at)
	if err != nil || len(tickets) != 1 || tickets[0].EffectiveSnoozedUntil == nil {
		t.Fatalf("pre-boundary: %+v %v", tickets, err)
	}
	tickets, err = s.listTicketsAt(ctx, TicketFilter{}, until)
	if err != nil || len(tickets) != 1 || tickets[0].EffectiveSnoozedUntil != nil || tickets[0].SnoozedByGroup != "" || tickets[0].SnoozedUntil == nil || tickets[0].Status != StatusTriage {
		t.Fatalf("expiry: %+v %v", tickets, err)
	}
	later := until.Add(time.Hour)
	if _, err := s.SnoozeTicket(ctx, ticket.ID, SnoozeUpdate{Until: &later}); err != nil {
		t.Fatal(err)
	}
	hidden, _ = s.GetTicket(ctx, ticket.ID)
	if hidden.SnoozedByGroup != "" || !hidden.EffectiveSnoozedUntil.Equal(later) {
		t.Fatalf("own maximum: %+v", hidden)
	}
	hidden, err = s.SnoozeTicket(ctx, ticket.ID, SnoozeUpdate{})
	if err != nil || hidden.SnoozedUntil != nil || hidden.SnoozedByGroup != root.Key {
		t.Fatalf("own wake bypassed parent: %+v %v", hidden, err)
	}
	if _, err := s.SnoozeGroup(ctx, root.ID, SnoozeUpdate{}); err != nil {
		t.Fatal(err)
	}
	visible, _ := s.GetTicket(ctx, ticket.ID)
	if visible.EffectiveSnoozedUntil != nil {
		t.Fatalf("parent wake: %+v", visible)
	}
	if _, err := s.SnoozeGroup(ctx, child.ID, SnoozeUpdate{Until: &until}); err != nil {
		t.Fatal(err)
	}
	roots, err = s.GroupRoots(ctx, GroupFilter{Snooze: SnoozeOnly})
	if err != nil || len(roots) != 1 || roots[0].EffectiveSnoozedUntil != nil || len(roots[0].Groups) != 1 {
		t.Fatalf("snoozed ancestor scaffolding: %+v %v", roots, err)
	}
}

func TestSnoozeDirectStateEventsAndStatusWake(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	due := time.Now().UTC().AddDate(0, 0, 9)
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "Due work", Status: StatusReady, DueAt: &due})
	if err != nil {
		t.Fatal(err)
	}
	until := futureSnoozeTime()
	rank := 2
	ticket, err = s.UpdateTicket(ctx, ticket.ID, TicketUpdate{Rank: &rank}, "test")
	if err != nil {
		t.Fatal(err)
	}
	ticket, err = s.SnoozeTicket(ctx, ticket.ID, SnoozeUpdate{Until: &until, Actor: "snoozer"})
	if err != nil {
		t.Fatal(err)
	}
	if ticket.Status != StatusTriage || ticket.WorkflowState != StatusTriage || ticket.Rank != nil || ticket.Turn != TurnAgent || ticket.DueAt == nil || ticket.DueAt.Format(DateLayout) != due.Format(DateLayout) {
		t.Fatalf("direct snooze: %+v", ticket)
	}
	events, err := s.ListTicketEvents(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) < 2 || events[len(events)-1].Kind != EventSnooze || events[len(events)-1].Actor != "snoozer" {
		t.Fatalf("events: %+v", events)
	}
	same := StatusTriage
	ticket, err = s.UpdateTicket(ctx, ticket.ID, TicketUpdate{Status: &same}, "waker")
	if err != nil || ticket.SnoozedUntil != nil {
		t.Fatalf("same-state wake: %+v %v", ticket, err)
	}
	if _, err := s.SnoozeTicket(ctx, ticket.ID, SnoozeUpdate{Until: &until}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RerankTicket(ctx, ticket.ID, RerankSpec{Before: true, Ref: 999}, "test"); err == nil {
		t.Fatal("bad rerank accepted")
	}
	ticket, _ = s.GetTicket(ctx, ticket.ID)
	if ticket.SnoozedUntil == nil || ticket.Status != StatusTriage {
		t.Fatalf("failed rerank woke work: %+v", ticket)
	}
	ticket, err = s.RerankTicket(ctx, ticket.ID, RerankSpec{Top: true}, "test")
	if err != nil || ticket.SnoozedUntil != nil || ticket.Status != StatusReady {
		t.Fatalf("rank did not wake: %+v %v", ticket, err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER reject_snooze_event BEFORE INSERT ON ticket_events WHEN NEW.kind='snooze' BEGIN SELECT RAISE(ABORT,'reject snooze event'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SnoozeTicket(ctx, ticket.ID, SnoozeUpdate{Until: &until}); err == nil {
		t.Fatal("snooze ignored audit failure")
	}
	ticket, _ = s.GetTicket(ctx, ticket.ID)
	if ticket.Status != StatusReady || ticket.SnoozedUntil != nil || ticket.Rank == nil {
		t.Fatalf("failed snooze changed work: %+v", ticket)
	}
	past := time.Now().Add(-time.Hour)
	if _, err := s.SnoozeTicket(ctx, ticket.ID, SnoozeUpdate{Until: &past}); err == nil {
		t.Fatal("past snooze accepted")
	}
}

func TestSnoozeCustomWorkflowAndRequiredEvidence(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	def, err := s.PutWorkflow(ctx, WorkflowDefinition{Key: "custom-snooze", InitialState: "waiting", States: []WorkflowState{
		{Name: "waiting", Label: "Waiting", Order: 10, Turn: TurnAgent},
		{Name: "done", Label: "Working", Order: 20, Queue: "now", Turn: TurnAgent},
		{Name: "finished", Label: "Finished", Order: 30, Terminal: true},
	}, Transitions: []WorkflowTransition{{Name: "resume", From: []string{"waiting"}, To: "done", Requirements: []WorkflowEvidenceRequirement{{Kind: "approval"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	until := futureSnoozeTime()
	for _, state := range []string{"waiting", "done", "finished"} {
		ticket, err := s.CreateTicket(ctx, Ticket{Title: state, WorkflowKey: def.Key, WorkflowState: state})
		if err != nil {
			t.Fatal(err)
		}
		result, err := s.SnoozeTicket(ctx, ticket.ID, SnoozeUpdate{Until: &until})
		if state != "waiting" {
			if err == nil || !strings.Contains(err.Error(), "explicit legal workflow transition") {
				t.Fatalf("accepted %s: %v", state, err)
			}
			continue
		}
		if err != nil || result.WorkflowState != "waiting" {
			t.Fatalf("custom snooze: %+v %v", result, err)
		}
		if _, err := s.TransitionTicket(ctx, ticket.ID, "resume", "", "test", "resume-attempt"); err == nil {
			t.Fatal("transition bypassed evidence")
		}
		result, _ = s.GetTicket(ctx, ticket.ID)
		if result.SnoozedUntil == nil {
			t.Fatal("rejected transition woke ticket")
		}
		if _, err := s.RecordWorkflowEvidence(ctx, ticket.ID, WorkflowEvidence{Kind: "approval", Payload: []byte(`{"ok":true}`)}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.TransitionTicket(ctx, ticket.ID, "resume", "", "test", "resume-attempt"); err != nil {
			t.Fatal(err)
		}
		result, _ = s.GetTicket(ctx, ticket.ID)
		if result.SnoozedUntil != nil || result.Status != "done" {
			t.Fatalf("custom resume: %+v", result)
		}
	}
}

func TestSnoozePaginationAndRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "snooze.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	root, _, hidden := snoozeFixture(t, s)
	until := futureSnoozeTime()
	if _, err := s.SnoozeGroup(ctx, root.ID, SnoozeUpdate{Until: &until}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := s.CreateTicket(ctx, Ticket{Title: "Visible"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []struct {
		filter SnoozeFilter
		count  int
	}{{SnoozeActive, 3}, {SnoozeOnly, 1}, {SnoozeAll, 4}} {
		page, err := s.ListTicketPage(ctx, TicketPageFilter{Snooze: test.filter, Page: 1, Limit: 1})
		if err != nil || page.Total != test.count || page.Matched != test.count || len(page.Tickets) != 1 {
			t.Fatalf("page %s: %+v %v", test.filter, page, err)
		}
	}
	if _, err := s.SnoozeTicket(ctx, hidden.ID, SnoozeUpdate{Until: &until, Actor: "persisted"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.GetTicket(ctx, hidden.ID)
	if err != nil || ticket.EffectiveSnoozedUntil == nil {
		t.Fatalf("restart: %+v %v", ticket, err)
	}
	events, err := s.ListTicketEvents(ctx, hidden.ID)
	if err != nil || events[len(events)-1].Kind != EventSnooze {
		t.Fatalf("restart events: %+v %v", events, err)
	}
	status := GroupReady
	group, err := s.UpdateGroup(ctx, root.ID, GroupUpdate{Status: &status})
	if err != nil || group.SnoozedUntil != nil {
		t.Fatalf("group status wake: %+v %v", group, err)
	}
}

func TestSnoozeDateUsesLocalMidnight(t *testing.T) {
	location, err := time.LoadLocation("America/Denver")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ date, want string }{{"2026-09-30", "2026-09-30T06:00:00Z"}, {"2026-12-01", "2026-12-01T07:00:00Z"}} {
		got, err := ParseSnoozeUntil(test.date, location)
		if err != nil || got.Format(time.RFC3339) != test.want {
			t.Fatalf("%s: %v %v", test.date, got, err)
		}
	}
	if _, err := ParseSnoozeUntil("2026-02-30", location); err == nil {
		t.Fatal("invalid date accepted")
	}
}

func TestOldEventCleanupCannotEraseSnoozeHistory(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "Deferred history"})
	if err != nil {
		t.Fatal(err)
	}
	until := futureSnoozeTime()
	if _, err := s.SnoozeTicket(ctx, ticket.ID, SnoozeUpdate{Until: &until, Actor: "keeper"}); err != nil {
		t.Fatal(err)
	}
	_, cleanupErr := s.db.ExecContext(ctx, `DELETE FROM ticket_events WHERE kind NOT IN (?, ?, ?, ?)`, EventStatus, EventGroup, EventTurn, EventWorkflow)
	events, err := s.ListTicketEvents(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, event := range events {
		if event.Kind == EventSnooze {
			found = true
		}
	}
	if !found {
		t.Fatalf("old cleanup erased snooze history (cleanup error: %v)", cleanupErr)
	}
	if cleanupErr == nil || !strings.Contains(cleanupErr.Error(), "update bitwing") {
		t.Fatalf("old client needs actionable error: %v", cleanupErr)
	}
	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatalf("current migration rejected history: %v", err)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM tickets WHERE id=?`, ticket.ID); err != nil {
		t.Fatalf("guard blocked legitimate ticket cascade: %v", err)
	}
	var remaining int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ticket_events WHERE ticket_id=?`, ticket.ID).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("cascade left events: %d %v", remaining, err)
	}
}

func TestSnoozeDoesNotReleaseBlockersAndDuplicateWakes(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	root, _, blocker := snoozeFixture(t, s)
	dependent, err := s.CreateTicket(ctx, Ticket{Title: "Dependent", Status: StatusReady})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.LinkTickets(ctx, blocker.ID, dependent.ID, LinkBlocks); err != nil {
		t.Fatal(err)
	}
	until := futureSnoozeTime()
	if _, err := s.SnoozeGroup(ctx, root.ID, SnoozeUpdate{Until: &until}); err != nil {
		t.Fatal(err)
	}
	blockers, err := s.OpenBlockers(ctx, dependent.ID)
	if err != nil || len(blockers) != 1 {
		t.Fatalf("snoozed blocker lost: %+v %v", blockers, err)
	}
	if _, err := s.SnoozeTicket(ctx, blocker.ID, SnoozeUpdate{Until: &until}); err != nil {
		t.Fatal(err)
	}
	closed, err := s.CloseAsDuplicate(ctx, blocker.ID, dependent.ID, "closer")
	if err != nil || closed.SnoozedUntil != nil || closed.Status != StatusCancelled {
		t.Fatalf("duplicate wake: %+v %v", closed, err)
	}
	if closed.EffectiveSnoozedUntil == nil || closed.SnoozedByGroup != root.Key {
		t.Fatalf("duplicate escaped ancestor: %+v", closed)
	}
	events, err := s.ListTicketEvents(ctx, blocker.ID)
	if err != nil {
		t.Fatal(err)
	}
	cleared := false
	for _, event := range events {
		if event.Kind == EventSnooze && event.To == "" && event.Actor == "closer" {
			cleared = true
		}
	}
	if !cleared {
		t.Fatalf("duplicate wake missing audit: %+v", events)
	}
}
