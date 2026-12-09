package work

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func seedTicketPages(tb testing.TB, s *Store, count int) {
	tb.Helper()
	_, err := s.db.Exec(`WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<?)
 INSERT INTO tickets(title,body,status,workflow_key,workflow_version,workflow_state,priority,effort,repo,created_at,updated_at)
 SELECT 'ticket '||x, CASE WHEN x=1 THEN 'needle-only-in-body CAFÉ 100% under_score' ELSE printf('%1500s','ordinary body') END,
 CASE WHEN x=5 THEN 'done' ELSE 'triage' END,?,?,CASE WHEN x=5 THEN 'done' ELSE 'triage' END,
 'P2','M',CASE WHEN x%2=0 THEN 'even' ELSE 'odd' END,'2026-09-07T12:00:00Z','2026-09-08T10:00:00Z' FROM n`, count, DefaultWorkflowKey, DefaultWorkflowVersion)
	if err != nil {
		tb.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO ticket_labels(ticket_id,label) SELECT id,CASE WHEN id%3=0 THEN 'special' ELSE 'normal' END FROM tickets`); err != nil {
		tb.Fatal(err)
	}
}

func TestTicketPagesCoverStableSummariesAndSearchFullBodies(t *testing.T) {
	s := openTestStore(t)
	seedTicketPages(t, s, 125)
	ctx := context.Background()
	first, err := s.ListTicketPage(ctx, TicketPageFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Tickets) != 50 || first.Total != 125 || first.Matched != 124 || first.Pages != 3 {
		t.Fatalf("page counts: %+v", first)
	}
	if _, err := s.CreateTicket(ctx, Ticket{Title: "newer than the page"}); err != nil {
		t.Fatal(err)
	}
	seen := map[int64]bool{}
	last := int64(126)
	for page := 1; page <= 3; page++ {
		got, err := s.ListTicketPage(ctx, TicketPageFilter{Page: page, Snapshot: first.Snapshot})
		if err != nil {
			t.Fatal(err)
		}
		for _, ticket := range got.Tickets {
			if ticket.ID >= last || seen[ticket.ID] || ticket.Body != "" {
				t.Fatalf("unstable/full row: %+v", ticket)
			}
			last = ticket.ID
			seen[ticket.ID] = true
			if len(ticket.Labels) != 1 || ticket.WorkflowMeta == nil {
				t.Fatalf("missing summary fields: %+v", ticket)
			}
		}
	}
	if len(seen) != 124 || seen[5] || seen[126] {
		t.Fatalf("traversal: %d", len(seen))
	}
	for _, query := range []string{"needle-only-in-body", "café", "100%", "under_score", "odd needle", "normal needle", "-ordinary"} {
		got, err := s.ListTicketPage(ctx, TicketPageFilter{Query: query, Snapshot: first.Snapshot})
		if err != nil {
			t.Fatal(err)
		}
		if got.Matched != 1 || got.Tickets[0].ID != 1 {
			t.Fatalf("query %q = %+v", query, got)
		}
	}
	full, err := s.GetTicket(ctx, 1)
	if err != nil || !strings.Contains(full.Body, "needle") {
		t.Fatalf("detail: %+v %v", full, err)
	}
}

func TestTicketPageFacetsExclusionsDatesAndGroupOrder(t *testing.T) {
	s := openTestStore(t)
	seedTicketPages(t, s, 125)
	ctx := context.Background()
	if _, err := s.db.Exec(`INSERT INTO groups(id,title,created_at,updated_at) VALUES(2,'two','',''),(11,'eleven','','')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE tickets SET group_id=CASE WHEN id>45 THEN 2 WHEN id>15 THEN 11 ELSE NULL END`); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		filter TicketPageFilter
		want   int
	}{
		{"positive status", TicketPageFilter{Selection: map[string]string{"status": "done"}}, 1},
		{"negative status", TicketPageFilter{Selection: map[string]string{"status": "-triage"}}, 0},
		{"closed", TicketPageFilter{All: true}, 125},
		{"empty", TicketPageFilter{Query: "absent", Page: 999}, 0},
		{"date", TicketPageFilter{CreatedAfter: time.Date(2026, 9, 8, 0, 0, 0, 0, time.UTC)}, 0},
		{"updated", TicketPageFilter{UpdatedAfter: time.Date(2026, 9, 8, 0, 0, 0, 0, time.UTC)}, 124},
		{"multiple includes and exclude", TicketPageFilter{Selection: map[string]string{"repo": "even,odd,-odd"}}, 62},
		{"label exclude", TicketPageFilter{Selection: map[string]string{"repo": "even", "label": "-special"}}, 42},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.ListTicketPage(ctx, tc.filter)
			if err != nil {
				t.Fatal(err)
			}
			if got.Matched != tc.want {
				t.Fatalf("matched=%d want %d", got.Matched, tc.want)
			}
			if got.Total != 125 {
				t.Fatalf("total=%d", got.Total)
			}
			for _, facet := range got.Facets {
				if facet.Key == "repo" && !reflect.DeepEqual(facet.Options, []TicketFacetOption{{"even", 62}, {"odd", 63}}) {
					t.Fatalf("facets=%+v", facet.Options)
				}
			}
		})
	}
	got, err := s.ListTicketPage(ctx, TicketPageFilter{GroupBy: true, Page: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got.GroupCounts["G-2"] != 80 || got.GroupCounts["G-11"] != 30 || got.GroupCounts[""] != 14 {
		t.Fatalf("groups=%v", got.GroupCounts)
	}
	for i, ticket := range got.Tickets {
		want := "G-2"
		if i >= 30 {
			want = "G-11"
		}
		if ticket.Group != want {
			t.Fatalf("row %d group=%s", i, ticket.Group)
		}
	}
}

func TestTicketPagePayloadStaysBoundedAsHistoryGrows(t *testing.T) {
	for _, count := range []int{125, 2500, 10000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			s := openTestStore(t)
			seedTicketPages(t, s, count)
			start := time.Now()
			page, err := s.ListTicketPage(context.Background(), TicketPageFilter{})
			if err != nil {
				t.Fatal(err)
			}
			elapsed := time.Since(start)
			beforeStart := time.Now()
			full, err := s.ListTickets(context.Background(), TicketFilter{All: true})
			if err != nil {
				t.Fatal(err)
			}
			beforeElapsed := time.Since(beforeStart)
			fullBody, err := json.Marshal(full)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("before history=%d rows=%d bytes=%d elapsed=%s", count, len(full), len(fullBody), beforeElapsed)

			body, err := json.Marshal(page)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("history=%d rows=%d bytes=%d elapsed=%s", count, len(page.Tickets), len(body), elapsed)
			if len(page.Tickets) != 50 || len(body) > 40000 {
				t.Fatalf("unbounded page: rows=%d bytes=%d", len(page.Tickets), len(body))
			}
		})
	}
}

func TestTicketPageSearchUsesRenderedKeyPrefix(t *testing.T) {
	s := openTestStore(t)
	seedTicketPages(t, s, 1)
	previous := ActiveKeyPrefix()
	t.Cleanup(func() { SetActiveKeyPrefix(previous) })
	if _, err := s.SetKeyPrefix(t.Context(), "PAY"); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListTicketPage(t.Context(), TicketPageFilter{Query: "pay-1 needle"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Matched != 1 || got.Tickets[0].Key != "PAY-1" {
		t.Fatalf("custom-key search: %+v", got)
	}
	got, err = s.ListTicketPage(t.Context(), TicketPageFilter{Query: "BW-1"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Matched != 0 {
		t.Fatalf("old-prefix search matched %d", got.Matched)
	}
}
