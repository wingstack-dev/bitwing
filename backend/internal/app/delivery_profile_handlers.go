package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func (s *Server) handleListDeliveryProfiles(w http.ResponseWriter, r *http.Request) {
	profiles, err := s.work.ListDeliveryProfiles(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "list delivery profiles", err)
		return
	}
	writeJSON(w, http.StatusOK, profiles)
}

func (s *Server) handlePutDeliveryProfile(w http.ResponseWriter, r *http.Request) {
	var profile work.DeliveryProfileDefinition
	if err := json.NewDecoder(r.Body).Decode(&profile); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode delivery profile", err)
		return
	}
	published, err := s.work.PutDeliveryProfile(r.Context(), profile)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "publish delivery profile", err)
		return
	}
	writeJSON(w, http.StatusCreated, published)
}

func (s *Server) handleGetDeliveryProfile(w http.ResponseWriter, r *http.Request) {
	version := 0
	if raw := r.URL.Query().Get("version"); raw != "" {
		var err error
		version, err = strconv.Atoi(raw)
		if err != nil || version <= 0 {
			writeError(w, r, http.StatusBadRequest, "parse delivery profile version", fmt.Errorf("version must be positive"))
			return
		}
	}
	profile, err := s.work.GetDeliveryProfile(r.Context(), r.PathValue("key"), version)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "get delivery profile", err)
		return
	}
	writeJSON(w, http.StatusOK, profile)
}

// handlePinTicketDeliveryProfile pins one repository's delivery profile to a
// ticket. An empty repository means the CLI's pin-all: activate every matching
// profile.
func (s *Server) handlePinTicketDeliveryProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := s.parseTicketParam(w, r)
	if !ok {
		return
	}
	var body struct {
		Repository string `json:"repository"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode delivery profile pin", err)
		return
	}
	if strings.TrimSpace(body.Repository) == "" {
		pins, err := s.work.ActivateDeliveryContracts(r.Context(), id)
		if err != nil {
			writeError(w, r, http.StatusConflict, "pin delivery profiles", err)
			return
		}
		writeJSON(w, http.StatusOK, pins)
		return
	}
	pin, err := s.work.PinDeliveryProfile(r.Context(), id, body.Repository)
	if err != nil {
		writeError(w, r, http.StatusConflict, "pin delivery profile", err)
		return
	}
	writeJSON(w, http.StatusOK, pin)
}

func (s *Server) handleOptOutTicketDeliveryProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := s.parseTicketParam(w, r)
	if !ok {
		return
	}
	var body struct {
		Repository string `json:"repository"`
		Reason     string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode delivery profile opt-out", err)
		return
	}
	decision, err := s.work.OptOutDeliveryProfile(r.Context(), id, body.Repository, body.Reason, ticketActor(r))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "record delivery profile opt-out", err)
		return
	}
	writeJSON(w, http.StatusOK, decision)
}

func (s *Server) handleTicketDeliveryContract(w http.ResponseWriter, r *http.Request) {
	id, ok := s.parseTicketParam(w, r)
	if !ok {
		return
	}
	contract, err := s.work.TicketDeliveryContract(r.Context(), id)
	if err != nil {
		writeError(w, r, ticketStatusCode(err), "get ticket delivery contract", err)
		return
	}
	writeJSON(w, http.StatusOK, contract)
}

func (s *Server) handleListTicketStages(w http.ResponseWriter, r *http.Request) {
	id, ok := s.parseTicketParam(w, r)
	if !ok {
		return
	}
	runs, err := s.work.ListDeliveryStageRuns(r.Context(), id)
	if err != nil {
		writeError(w, r, ticketStatusCode(err), "list delivery stages", err)
		return
	}
	writeJSON(w, http.StatusOK, runs)
}
