package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func (s *Server) handleListChores(w http.ResponseWriter, r *http.Request) {
	executor := r.URL.Query().Get("executor")
	var (
		chores []work.Chore
		err    error
	)
	due := r.URL.Query().Get("due")
	if due == "1" || due == "true" {
		chores, err = s.work.DueChores(r.Context(), executor)
	} else {
		chores, err = s.work.ListChores(r.Context(), executor)
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "list chores", err)
		return
	}
	writeJSON(w, http.StatusOK, chores)
}

func (s *Server) handleUpsertChore(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name       string             `json:"name"`
		Prompt     string             `json:"prompt"`
		Executor   string             `json:"executor"`
		Cadence    string             `json:"cadence"`
		PolicyRefs []string           `json:"policy_refs"`
		Contract   work.ChoreContract `json:"contract"`
		Enabled    *bool              `json:"enabled"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode chore", err)
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	chore := work.Chore{
		Name: body.Name, Prompt: body.Prompt, Executor: body.Executor,
		Cadence: body.Cadence, PolicyRefs: body.PolicyRefs,
		Contract: body.Contract, Enabled: enabled,
	}
	chore, err := s.work.AddChore(r.Context(), chore)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "upsert chore", err)
		return
	}
	writeJSON(w, http.StatusOK, chore)
}

func (s *Server) handleGetChore(w http.ResponseWriter, r *http.Request) {
	chore, err := s.work.GetChore(r.Context(), r.PathValue("name"))
	if err != nil {
		writeError(w, r, choreStatusCode(err), "get chore", err)
		return
	}
	writeJSON(w, http.StatusOK, chore)
}

func (s *Server) handleClaimChore(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Holder string `json:"holder"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode chore claim", err)
		return
	}
	run, err := s.work.ClaimChore(r.Context(), r.PathValue("name"), body.Holder)
	if err != nil {
		writeError(w, r, choreStatusCode(err), "claim chore", err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) handleToggleChore(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode toggle", err)
		return
	}
	chore, err := s.work.GetChore(r.Context(), name)
	if err != nil {
		writeError(w, r, choreStatusCode(err), "get chore", err)
		return
	}
	chore.Enabled = body.Enabled
	chore, err = s.work.AddChore(r.Context(), chore)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "toggle chore", err)
		return
	}
	writeJSON(w, http.StatusOK, chore)
}

func (s *Server) handleChoreRunSummary(w http.ResponseWriter, r *http.Request) {
	if rejectUnknownQuery(w, r, "summarize chore runs") {
		return
	}
	summary, err := s.work.SummarizeChoreRuns(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "summarize chore runs", err)
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handleListChoreRuns(w http.ResponseWriter, r *http.Request) {
	if rejectUnknownQuery(w, r, "list chore runs", "chore", "page", "limit", "snapshot") {
		return
	}
	query := r.URL.Query()
	f := work.ChoreRunPageFilter{Chore: query.Get("chore")}
	for _, param := range []struct {
		name   string
		target *int
	}{{"page", &f.Page}, {"limit", &f.Limit}} {
		if raw := query.Get(param.name); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 || (param.name == "limit" && n > 200) {
				writeError(w, r, http.StatusBadRequest, "parse chore page", fmt.Errorf("%s must be a positive integer (limit at most 200)", param.name))
				return
			}
			*param.target = n
		}
	}
	if raw := query.Get("snapshot"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			writeError(w, r, http.StatusBadRequest, "parse chore page", errors.New("snapshot must be a nonnegative run ID"))
			return
		}
		f.Snapshot = n
	}
	page, err := s.work.PageChoreRuns(r.Context(), f)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "list chore runs", err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleDescribeChoreOutcome(w http.ResponseWriter, r *http.Request) {
	id, err := choreRunID(r)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "parse chore run", err)
		return
	}
	discovery, err := s.work.DescribeChoreOutcome(r.Context(), id)
	if err != nil {
		writeError(w, r, choreStatusCode(err), "describe chore outcome", err)
		return
	}
	writeJSON(w, http.StatusOK, discovery)
}

// handleListChoreOutcomes serves accepted outcome receipts: ?run=<id> and ?chore
// are mutually exclusive, and ?limit=<n> bounds a read whose rows each carry an
// envelope.
func (s *Server) handleListChoreOutcomes(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	chore := strings.TrimSpace(query.Get("chore"))
	runParam := strings.TrimSpace(query.Get("run"))
	limit := 0
	if v := strings.TrimSpace(query.Get("limit")); v != "" {
		parsed, err := strconv.Atoi(v)
		if err != nil || parsed <= 0 {
			writeError(w, r, http.StatusBadRequest, "list chore outcomes",
				errors.New("limit must be a positive integer"))
			return
		}
		limit = parsed
	}
	if runParam != "" {
		if chore != "" {
			writeError(w, r, http.StatusBadRequest, "list chore outcomes",
				errors.New("run and chore cannot be combined; run names one delivery"))
			return
		}
		runID, err := strconv.ParseInt(runParam, 10, 64)
		if err != nil || runID <= 0 {
			writeError(w, r, http.StatusBadRequest, "list chore outcomes",
				errors.New("run must be a positive integer"))
			return
		}
		delivery, err := s.work.GetChoreOutcome(r.Context(), runID)
		if err != nil {
			writeError(w, r, choreStatusCode(err), "get chore outcome", err)
			return
		}
		writeJSON(w, http.StatusOK, []work.ChoreOutcomeDelivery{delivery})
		return
	}
	deliveries, err := s.work.ListChoreOutcomes(r.Context(), chore, limit)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "list chore outcomes", err)
		return
	}
	writeJSON(w, http.StatusOK, deliveries)
}

func (s *Server) handleDeliverChoreOutcome(w http.ResponseWriter, r *http.Request) {
	id, err := choreRunID(r)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "parse chore run", err)
		return
	}
	var envelope work.ChoreOutcomeEnvelope
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&envelope); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode chore outcome", err)
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("multiple JSON values")
		}
		writeError(w, r, http.StatusBadRequest, "decode chore outcome", err)
		return
	}
	if envelope.RunID != id {
		writeError(w, r, http.StatusBadRequest, "deliver chore outcome",
			fmt.Errorf("outcome run_id %d does not match URL run %d", envelope.RunID, id))
		return
	}
	receipt, err := s.work.DeliverChoreOutcome(r.Context(), envelope)
	if err != nil {
		writeError(w, r, choreStatusCode(err), "deliver chore outcome", err)
		return
	}
	writeJSON(w, http.StatusOK, receipt)
}

func choreRunID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("chore run id must be a positive integer")
	}
	return id, nil
}

func choreStatusCode(err error) int {
	switch {
	case errors.Is(err, work.ErrChoreClaimed), errors.Is(err, work.ErrChoreNotDue), errors.Is(err, work.ErrChoreOutcomeRequired):
		return http.StatusConflict
	case errors.Is(err, work.ErrChoreOutcomeMissing), errors.Is(err, work.ErrChoreNotFound), errors.Is(err, work.ErrChoreRunNotFound):
		return http.StatusNotFound
	default:
		return http.StatusBadRequest
	}
}
