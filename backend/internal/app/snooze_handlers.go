package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func decodeSnooze(w http.ResponseWriter, r *http.Request) (work.SnoozeUpdate, bool) {
	var body struct {
		Until json.RawMessage `json:"until"`
		Actor string          `json:"actor,omitempty"`
	}
	if !decodeChecklist(w, r, &body) {
		return work.SnoozeUpdate{}, false
	}
	input := work.SnoozeUpdate{Actor: body.Actor}
	if input.Actor == "" {
		input.Actor = ticketActor(r)
	}
	if len(body.Until) == 0 {
		writeError(w, r, 400, "snooze", errors.New("until is required; use null to wake"))
		return input, false
	}
	if string(body.Until) != "null" {
		var until time.Time
		if err := json.Unmarshal(body.Until, &until); err != nil {
			writeError(w, r, 400, "snooze", err)
			return input, false
		}
		input.Until = &until
	}
	return input, true
}

func (s *Server) handleSnoozeTicket(w http.ResponseWriter, r *http.Request) {
	id, ok := s.parseTicketParam(w, r)
	if !ok {
		return
	}
	input, ok := decodeSnooze(w, r)
	if !ok {
		return
	}
	ticket, err := s.work.SnoozeTicket(r.Context(), id, input)
	if err != nil {
		writeError(w, r, ticketStatusCode(err), "snooze ticket", err)
		return
	}
	writeJSON(w, 200, ticket)
}

func (s *Server) handleSnoozeGroup(w http.ResponseWriter, r *http.Request) {
	id, err := work.ParseGroupKey(r.PathValue("key"))
	if err != nil {
		writeError(w, r, 400, "snooze group", err)
		return
	}
	input, ok := decodeSnooze(w, r)
	if !ok {
		return
	}
	group, err := s.work.SnoozeGroup(r.Context(), id, input)
	if err != nil {
		writeError(w, r, ticketStatusCode(err), "snooze group", err)
		return
	}
	writeJSON(w, 200, group)
}
