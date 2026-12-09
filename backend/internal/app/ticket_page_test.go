package app

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestTicketPageHTTPBoundsAndValidation(t *testing.T) {
	ts := newTestServer(t)
	for _, query := range []string{"?limit=0", "?limit=-1", "?limit=201", "?limit=bad", "?snapshot=-1", "?snapshot=bad", "?turn=-stranger"} {
		var body map[string]any
		if code := getJSON(t, ts.URL+"/api/work/tickets"+query, &body); code != http.StatusBadRequest {
			t.Fatalf("%s: %d", query, code)
		}
	}
	for _, query := range []string{"", "?page=-1", "?page=0", "?page=invalid", "?page=1.5", "?page=99999999999999999"} {
		var page work.TicketPage
		if code := getJSON(t, ts.URL+"/api/work/tickets"+query, &page); code != http.StatusOK {
			t.Fatalf("%s: %d", query, code)
		}
		if page.Page != 1 || page.Limit != 50 || page.Total != 1 || len(page.Tickets) != 1 || page.Tickets[0].Body != "" {
			t.Fatalf("%s: %+v", query, page)
		}
	}
}

func TestTicketPageDateCutoffsPreserveBrowserMidnight(t *testing.T) {
	now := time.Date(2026, 9, 8, 6, 30, 0, 0, time.UTC)
	for _, raw := range []string{"2026-09-08T06:00:00.000Z", "2026-09-08T00:00:00Z", "2026-09-08T00:00:00-06:00"} {
		q := url.Values{"created": {"today"}, "updated": {"7d"}, "day_start": {raw}}
		f, err := ticketPageFilter(q, now)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := time.Parse(time.RFC3339Nano, raw)
		if !f.CreatedAfter.Equal(want) || !f.UpdatedAfter.Equal(now.Add(-7*24*time.Hour)) {
			t.Fatalf("%s: %+v", raw, f)
		}
	}
	f, err := ticketPageFilter(url.Values{"created": {"unknown"}, "updated": {"today"}, "day_start": {"invalid"}}, now)
	if err != nil {
		t.Fatal(err)
	}
	if !f.CreatedAfter.IsZero() || !f.UpdatedAfter.Equal(time.Date(2026, 9, 8, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("fallback: %+v", f)
	}
}
