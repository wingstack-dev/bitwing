package app

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestSnoozeAPIKeepsDetailsAndFiltersActiveViews(t *testing.T) {
	ts := newTestServer(t)
	ctx := context.Background()
	store, err := work.Open(ctx, work.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	group, err := store.CreateGroup(ctx, work.Group{Title: "Quiet group"})
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := store.CreateTicketInGroup(ctx, work.Ticket{Title: "Quiet ticket", Status: work.StatusReady}, group.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	until := time.Now().AddDate(0, 0, 2)
	if code := postJSON(t, ts.URL+"/api/work/groups/"+group.Key+"/snooze", map[string]any{"until": until}, &group); code != 200 {
		t.Fatalf("group snooze: %d", code)
	}
	var page work.TicketPage
	for _, test := range []struct {
		query string
		want  int
	}{{"", 1}, {"?snooze=all", 2}, {"?snooze=snoozed", 1}} {
		if code := getJSON(t, ts.URL+"/api/work/tickets"+test.query, &page); code != 200 || page.Total != test.want {
			t.Fatalf("tickets %s: %d %+v", test.query, code, page)
		}
	}
	var roots []work.GroupNode
	if code := getJSON(t, ts.URL+"/api/work/groups", &roots); code != 200 || len(roots) != 0 {
		t.Fatalf("active groups: %d %+v", code, roots)
	}
	var detail work.GroupNode
	if code := getJSON(t, ts.URL+"/api/work/groups/"+group.Key, &detail); code != 200 || len(detail.Tickets) != 1 || detail.Tickets[0].EffectiveSnoozedUntil == nil || detail.Complete {
		t.Fatalf("group detail: %d %+v", code, detail)
	}
	var queue []work.Ticket
	if code := getJSON(t, ts.URL+"/api/work/queue", &queue); code != 200 || len(queue) != 0 {
		t.Fatalf("queue: %d %+v", code, queue)
	}
	endpoint := ts.URL + "/api/work/tickets/" + ticket.Key + "/snooze"
	if code := postJSON(t, endpoint, map[string]any{}, nil); code != 400 {
		t.Fatalf("omitted until: %d", code)
	}
	if code := postJSON(t, endpoint, map[string]any{"until": "2026-01-01T00:00:00Z"}, nil); code != 400 {
		t.Fatalf("past until: %d", code)
	}
	if code := postJSON(t, endpoint, map[string]any{"until": until, "unknown": true}, nil); code != 400 {
		t.Fatalf("unknown field: %d", code)
	}
	if code := postJSON(t, endpoint, map[string]any{"until": until}, &ticket); code != 200 || ticket.Status != work.StatusTriage {
		t.Fatalf("ticket snooze: %d %+v", code, ticket)
	}
	if code := postJSON(t, endpoint, map[string]any{"until": nil}, &ticket); code != 200 {
		t.Fatalf("own wake: %d", code)
	}
	// safety: use a fresh target because omitted JSON fields do not clear reused Go structs.
	var awakened work.Ticket
	if code := getJSON(t, ts.URL+"/api/work/tickets/"+ticket.Key, &awakened); code != 200 || awakened.SnoozedUntil != nil || awakened.EffectiveSnoozedUntil == nil {
		t.Fatalf("inherited wake: %d %+v", code, awakened)
	}
	if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/groups/"+group.Key, map[string]any{"status": "ready"}, nil); code != 200 {
		t.Fatal(code)
	}
	if code := getJSON(t, ts.URL+"/api/work/tickets", &page); code != 200 || page.Total != 2 {
		t.Fatalf("parent status did not wake: %d %+v", code, page)
	}
	var body map[string]any
	for _, path := range []string{"/api/work/tickets?snooze=wrong", "/api/work/groups?snooze=wrong"} {
		if code := getJSON(t, ts.URL+path, &body); code != 400 {
			t.Fatalf("invalid filter %s: %d", path, code)
		}
	}
}

func TestSnoozeSummaryKeepsHistoricalThroughput(t *testing.T) {
	ts := newTestServer(t)
	ctx := context.Background()
	store, err := work.Open(ctx, work.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	group, err := store.CreateGroup(ctx, work.Group{Title: "History"})
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{work.StatusDone, work.StatusReady} {
		if _, err := store.CreateTicketInGroup(ctx, work.Ticket{Title: status, Status: status, Priority: "P1"}, group.ID, "test"); err != nil {
			t.Fatal(err)
		}
	}
	var before, after workSummary
	if code := getJSON(t, ts.URL+"/api/work/summary", &before); code != 200 {
		t.Fatal(code)
	}
	until := time.Now().AddDate(0, 0, 1)
	if _, err := store.SnoozeGroup(ctx, group.ID, work.SnoozeUpdate{Until: &until}); err != nil {
		t.Fatal(err)
	}
	if code := getJSON(t, ts.URL+"/api/work/summary", &after); code != 200 {
		t.Fatal(code)
	}
	if after.DoneLast7d != before.DoneLast7d || after.CreatedLast7d != before.CreatedLast7d || len(after.RecentDone) != len(before.RecentDone) {
		t.Fatalf("snooze rewrote history: before=%+v after=%+v", before, after)
	}
	if after.Open != before.Open-1 || len(after.Urgent) != len(before.Urgent)-1 || after.Counts[work.StatusReady] != 0 {
		t.Fatalf("summary retained snoozed active work: %+v", after)
	}
}
