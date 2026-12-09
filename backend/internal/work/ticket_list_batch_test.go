package work

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestListTicketsMatchesIndividualRecords(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	def, err := s.PutWorkflow(ctx, testWorkflow("listing"))
	if err != nil {
		t.Fatal(err)
	}
	for i := range 12 {
		ticket := Ticket{Title: fmt.Sprintf("record %d", i), Body: "body-only match", Labels: []string{"zeta", "alpha"}, Repo: "sample"}
		if i%2 == 0 {
			ticket.WorkflowKey = def.Key
		}
		if _, err := s.CreateTicket(ctx, ticket); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []TicketFilter{{All: true}, {Query: "body-only", Label: "alpha,zeta"}, {Query: "-body-only"}, {Repo: "absent"}} {
		list, err := s.ListTickets(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		for i, ticket := range list {
			if i > 0 && list[i-1].ID <= ticket.ID {
				t.Fatalf("unstable order: %v", list)
			}
			individual, err := s.GetTicket(ctx, ticket.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(ticket, individual) {
				t.Fatalf("list/show differ: list=%+v show=%+v", ticket, individual)
			}
		}
		if f.Query == "body-only" && len(list) != 12 {
			t.Fatalf("label join duplicated or lost matches: %d", len(list))
		}
		if (f.Query == "-body-only" || f.Repo == "absent") && len(list) != 0 {
			t.Fatalf("filter returned %d tickets", len(list))
		}
	}
}

func BenchmarkListTicketsHistory(b *testing.B) {
	template, err := migratedTestStoreTemplate()
	if err != nil {
		b.Fatal(err)
	}
	path := filepath.Join(b.TempDir(), "history.db")
	if err := os.WriteFile(path, template, 0o600); err != nil {
		b.Fatal(err)
	}
	s, err := openWritableStore(path)
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if err := s.activateKeyPrefix(ctx); err != nil {
		b.Fatal(err)
	}
	_, err = s.db.ExecContext(ctx, `WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<2305)
 INSERT INTO tickets(title,body,status,workflow_key,workflow_version,workflow_state,priority,effort,repo,created_at,updated_at)
 SELECT 'ticket '||x, printf('%1500s','body'), CASE WHEN x%4=0 THEN 'triage' ELSE 'done' END,
 ?, ?,CASE WHEN x%4=0 THEN 'triage' ELSE 'done' END,'P2','M','sample','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z' FROM n`, DefaultWorkflowKey, DefaultWorkflowVersion)
	if err != nil {
		b.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `INSERT INTO ticket_labels(ticket_id,label) SELECT id,'sample' FROM tickets`); err != nil {
		b.Fatal(err)
	}
	for _, all := range []bool{false, true} {
		b.Run(fmt.Sprintf("all=%t", all), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				tickets, err := s.ListTickets(ctx, TicketFilter{All: all})
				if err != nil {
					b.Fatal(err)
				}
				want := 576
				if all {
					want = 2305
				}
				if len(tickets) != want {
					b.Fatalf("got %d tickets, want %d", len(tickets), want)
				}
			}
		})
	}
}

func TestGroupTicketsKeepAscendingHistoryAndIndependentLabels(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	group, err := s.CreateGroup(ctx, Group{Title: "history"})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 4 {
		ticket, err := s.CreateTicket(ctx, Ticket{Title: fmt.Sprintf("grouped %d", i), Labels: []string{"grouped"}})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.AddTicketToGroup(ctx, group.ID, ticket.ID, "test"); err != nil {
			t.Fatal(err)
		}
	}
	tickets, err := s.GroupTickets(ctx, group.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tickets) != 4 {
		t.Fatalf("got %d tickets", len(tickets))
	}
	for i, ticket := range tickets {
		if i > 0 && tickets[i-1].ID >= ticket.ID {
			t.Fatal("group history is not ascending")
		}
		if ticket.LastActivityAt == nil || ticket.LastActivityAt.Before(ticket.UpdatedAt) {
			t.Fatalf("group ticket missing activity: %+v", ticket)
		}
		ticket.LastActivityAt = nil
		individual, err := s.GetTicket(ctx, ticket.ID)
		if err != nil || !reflect.DeepEqual(ticket, individual) {
			t.Fatalf("group/show differ: %+v %+v %v", ticket, individual, err)
		}
	}
	tickets[0].Labels[0] = "changed"
	if tickets[1].Labels[0] != "grouped" {
		t.Fatal("labels share backing storage")
	}
}

func TestGroupRootsMatchIndividualTrees(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	root, err := s.CreateGroup(ctx, Group{Title: "root", Labels: []string{"visible"}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := s.CreateGroup(ctx, Group{Title: "child", ParentID: root.ID})
	if err != nil {
		t.Fatal(err)
	}
	cancelled, err := s.CreateGroup(ctx, Group{Title: "cancelled", ParentID: root.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateGroup(ctx, cancelled.ID, GroupUpdate{Status: groupStatusPointer(GroupCancelled)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateGroup(ctx, Group{Title: "empty"}); err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		ticket, err := s.CreateTicket(ctx, Ticket{Title: fmt.Sprintf("child %d", i), Labels: []string{"member"}})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.AddTicketToGroup(ctx, child.ID, ticket.ID, "test"); err != nil {
			t.Fatal(err)
		}
	}
	for _, cancelled := range []bool{false, true} {
		roots, err := s.GroupRoots(ctx, GroupFilter{IncludeCancelled: cancelled})
		if err != nil {
			t.Fatal(err)
		}
		if len(roots) != 2 {
			t.Fatalf("root count = %d", len(roots))
		}
		for _, root := range roots {
			tree, err := s.GroupTree(ctx, root.ID, cancelled)
			if err != nil || !reflect.DeepEqual(root, tree) {
				t.Fatalf("forest/tree differ: %+v %+v %v", root, tree, err)
			}
		}
	}
}
