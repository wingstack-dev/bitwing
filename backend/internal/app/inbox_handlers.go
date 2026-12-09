package app

import (
	"encoding/json"
	"net/http"
	"strconv"
)

// handleNeedsHumanInbox hides acknowledgements by default (with a hidden_acks count); ?all=true includes them.
func (s *Server) handleNeedsHumanInbox(w http.ResponseWriter, r *http.Request) {
	includeAcks, _ := strconv.ParseBool(r.URL.Query().Get("all"))
	inbox, err := s.work.NeedsHumanInbox(r.Context(), includeAcks)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "needs-human inbox", err)
		return
	}
	writeJSON(w, http.StatusOK, inbox)
}

func (s *Server) handleResolveEscalation(w http.ResponseWriter, r *http.Request) {
	id, ok := s.parseTicketParam(w, r)
	if !ok {
		return
	}
	var body struct {
		Answer string `json:"answer"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode escalation answer", err)
		return
	}
	esc, err := s.work.ResolveEscalation(r.Context(), id, ticketActor(r), body.Answer)
	if err != nil {
		writeError(w, r, ticketStatusCode(err), "resolve escalation", err)
		return
	}
	writeJSON(w, http.StatusOK, esc)
}

func (s *Server) handleHandOffEscalation(w http.ResponseWriter, r *http.Request) {
	id, ok := s.parseTicketParam(w, r)
	if !ok {
		return
	}
	var body struct {
		To    string `json:"to"`
		Tried string `json:"tried"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode escalation handoff", err)
		return
	}
	esc, err := s.work.HandOffEscalation(r.Context(), id, ticketActor(r), body.To, body.Tried)
	if err != nil {
		writeError(w, r, ticketStatusCode(err), "hand off escalation", err)
		return
	}
	writeJSON(w, http.StatusOK, esc)
}
