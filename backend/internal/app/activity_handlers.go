package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

type activityBody struct {
	Message  string `json:"message"`
	Kind     string `json:"kind"`
	Actor    string `json:"actor"`
	Ticket   string `json:"ticket"`
	Group    string `json:"group"`
	Commit   string `json:"commit"`
	Standard string `json:"standard"`
}

func (b activityBody) activity() work.Activity {
	return work.Activity{
		Message:  b.Message,
		Kind:     b.Kind,
		Actor:    b.Actor,
		Ticket:   b.Ticket,
		Group:    b.Group,
		Commit:   b.Commit,
		Standard: b.Standard,
	}
}

// safety: dashboard activity views consume full records; CLI indexes carry selection metadata.
func (s *Server) handleActivityLog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := work.ActivityFilter{
		Kind:   q.Get("kind"),
		Actor:  q.Get("actor"),
		Ticket: q.Get("ticket"),
		Query:  q.Get("q"),
	}
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			f.Limit = n
		}
	}
	if v := q.Get("since"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.Since = &t
		}
	}
	entries, err := s.work.ActivityLog(r.Context(), f)
	if err != nil {
		writeError(w, r, activityStatusCode(err), "list activity", err)
		return
	}
	writeJSON(w, http.StatusOK, entries)
}

// handleRecordActivity appends a one-off activity through the store path the CLI
// `activity add` uses, returning the recorded entry with its key.
func (s *Server) handleRecordActivity(w http.ResponseWriter, r *http.Request) {
	var body activityBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode record", err)
		return
	}
	a, err := s.work.RecordActivity(r.Context(), body.activity())
	if err != nil {
		writeError(w, r, activityStatusCode(err), "record activity", err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

// handleBrief serves the high-level briefing over the activity spine with the
// same narrowing parameters.
func (s *Server) handleBrief(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := work.ActivityFilter{
		Kind:   q.Get("kind"),
		Actor:  q.Get("actor"),
		Ticket: q.Get("ticket"),
		Query:  q.Get("q"),
	}
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			f.Limit = n
		}
	}
	if v := q.Get("since"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.Since = &t
		}
	}
	b, err := s.work.Brief(r.Context(), f)
	if err != nil {
		writeError(w, r, activityStatusCode(err), "brief", err)
		return
	}
	writeJSON(w, http.StatusOK, b)
}

func activityStatusCode(err error) int {
	if errors.Is(err, work.ErrTicketNotFound) {
		return http.StatusNotFound
	}
	return http.StatusBadRequest
}
