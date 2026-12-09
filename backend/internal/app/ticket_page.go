package app

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func (s *Server) handleListTickets(w http.ResponseWriter, r *http.Request) {
	if rejectUnknownQuery(w, r, "list tickets", "status", "turn", "priority", "effort", "repo", "label", "group", "ack", "q", "all", "closed", "groupby", "overdue", "escalated", "due_within", "acknowledged", "created", "updated", "day_start", "page", "limit", "snapshot", "snooze") {
		return
	}
	f, err := ticketPageFilter(r.URL.Query(), time.Now())
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "parse ticket page", err)
		return
	}
	page, err := s.work.ListTicketPage(r.Context(), f)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "list tickets", err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func ticketPageFilter(q url.Values, now time.Time) (work.TicketPageFilter, error) {
	f := work.TicketPageFilter{Snooze: work.SnoozeFilter(q.Get("snooze")), Selection: map[string]string{}, Query: q.Get("q"), Page: 1}
	if err := work.ValidateSnoozeFilter(f.Snooze); err != nil {
		return f, err
	}
	truth := func(key string) bool { return q.Get(key) == "1" || q.Get(key) == "true" }
	f.All = truth("all") || truth("closed")
	f.GroupBy = truth("groupby")
	f.Overdue = truth("overdue")
	f.Escalated = truth("escalated")
	for _, key := range []string{"status", "turn", "priority", "effort", "repo", "label", "group", "ack"} {
		f.Selection[key] = q.Get(key)
	}
	for _, value := range strings.Split(q.Get("turn"), ",") {
		if err := work.ValidateTurnFilter(strings.TrimPrefix(value, "-")); err != nil {
			return f, err
		}
	}
	switch q.Get("acknowledged") {
	case "1", "true":
		f.Selection["ack"] = "acknowledged"
	case "0", "false":
		f.Selection["ack"] = "unacknowledged"
	}
	if raw := q.Get("due_within"); raw != "" {
		days, err := strconv.Atoi(raw)
		if err != nil {
			return f, fmt.Errorf("due_within must be a whole number of days")
		}
		f.DueWithin = &days
	}
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 200 {
			return f, fmt.Errorf("limit must be between 1 and 200")
		}
		f.Limit = n
	}
	if raw := q.Get("snapshot"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			return f, fmt.Errorf("snapshot must be a nonnegative ticket ID")
		}
		f.Snapshot = n
	}
	if raw := q.Get("page"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && !strings.HasPrefix(raw, "+") {
			f.Page = n
		}
	}
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if raw := q.Get("day_start"); raw != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			day = parsed
		}
	}
	after := func(value string) time.Time {
		switch value {
		case "today":
			return day
		case "7d":
			return now.Add(-7 * 24 * time.Hour)
		case "30d":
			return now.Add(-30 * 24 * time.Hour)
		}
		return time.Time{}
	}
	f.CreatedAfter = after(q.Get("created"))
	f.UpdatedAfter = after(q.Get("updated"))
	return f, nil
}
