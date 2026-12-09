package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// safety: dashboard finding views consume full records; CLI indexes carry selection metadata.
func (s *Server) handleListFindings(w http.ResponseWriter, r *http.Request) {
	if rejectUnknownQuery(w, r, "list findings", "source", "kind", "label", "repo",
		"severity", "status", "ticket", "all", "sustained", "q", "limit", "offset",
		"after_severity", "after_id") {
		return
	}
	q := r.URL.Query()
	f := work.FindingFilter{
		Source:    q.Get("source"),
		Kind:      q.Get("kind"),
		Label:     q.Get("label"),
		Repo:      q.Get("repo"),
		Severity:  q.Get("severity"),
		Status:    q.Get("status"),
		Query:     q.Get("q"),
		Ticket:    q.Get("ticket"),
		All:       isTrue(q.Get("all")),
		Sustained: isTrue(q.Get("sustained")),
	}
	for key, target := range map[string]*int{"limit": &f.Limit, "offset": &f.Offset} {
		raw := strings.TrimSpace(q.Get(key))
		if raw == "" {
			continue
		}
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 || key == "limit" && (value == 0 || value > 1000) {
			writeError(w, r, http.StatusBadRequest, "list findings",
				fmt.Errorf("%s must be %s", key, map[string]string{"limit": "between 1 and 1000", "offset": "zero or greater"}[key]))
			return
		}
		*target = value
	}
	afterSeverity := strings.TrimSpace(strings.ToLower(q.Get("after_severity")))
	afterID := strings.TrimSpace(q.Get("after_id"))
	if (afterSeverity == "") != (afterID == "") {
		writeError(w, r, http.StatusBadRequest, "list findings", fmt.Errorf("after_severity and after_id must be provided together"))
		return
	}
	if afterSeverity != "" {
		valid := afterSeverity == work.SeverityCritical || afterSeverity == work.SeverityHigh ||
			afterSeverity == work.SeverityMedium || afterSeverity == work.SeverityLow
		id, err := strconv.ParseInt(afterID, 10, 64)
		if !valid || err != nil || id <= 0 {
			writeError(w, r, http.StatusBadRequest, "list findings", fmt.Errorf("finding cursor is invalid"))
			return
		}
		f.AfterSeverity, f.AfterID = afterSeverity, id
	}
	if strings.TrimSpace(f.Ticket) != "" {
		for _, ticket := range strings.Split(f.Ticket, ",") {
			raw := strings.TrimSpace(ticket)
			ticket = strings.TrimSpace(strings.TrimPrefix(raw, "-"))
			if ticket == "" {
				writeError(w, r, http.StatusBadRequest, "list findings", fmt.Errorf("ticket filter %q is invalid", raw))
				return
			}
			if _, err := work.ParseTicketKey(ticket); err != nil {
				writeError(w, r, http.StatusBadRequest, "list findings", err)
				return
			}
		}
	}
	findings, err := s.work.ListFindings(r.Context(), f)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "list findings", err)
		return
	}
	writeJSON(w, http.StatusOK, findings)
}

func (s *Server) handleFindingFacets(w http.ResponseWriter, r *http.Request) {
	if rejectUnknownQuery(w, r, "list finding facets") {
		return
	}
	facets, err := s.work.FindingFacets(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "list finding facets", err)
		return
	}
	writeJSON(w, http.StatusOK, facets)
}

func (s *Server) handleAddFinding(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind     string   `json:"kind"`
		Message  string   `json:"message"`
		Severity string   `json:"severity"`
		Source   string   `json:"source"`
		Repo     string   `json:"repo"`
		Ticket   string   `json:"ticket"`
		Actor    string   `json:"actor"`
		Labels   []string `json:"labels"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode finding", err)
		return
	}
	fnd, err := s.work.AddFinding(r.Context(), work.ManualFinding{
		Kind:     body.Kind,
		Message:  body.Message,
		Severity: body.Severity,
		Source:   body.Source,
		Repo:     body.Repo,
		Ticket:   body.Ticket,
		Actor:    body.Actor,
		Labels:   body.Labels,
	})
	if err != nil {
		writeError(w, r, findingStatusCode(err), "add finding", err)
		return
	}
	writeJSON(w, http.StatusOK, fnd)
}

// handleListCheckSources tells a passing ledger apart from one whose checks
// have stopped running, which both read as clean.
func (s *Server) handleListCheckSources(w http.ResponseWriter, r *http.Request) {
	sources, err := s.work.ListCheckSources(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "list check sources", err)
		return
	}
	writeJSON(w, http.StatusOK, sources)
}

func (s *Server) handleGetFinding(w http.ResponseWriter, r *http.Request) {
	id, ok := parseFindingParam(w, r)
	if !ok {
		return
	}
	fnd, err := s.work.GetFinding(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "get finding", err)
		return
	}
	writeJSON(w, http.StatusOK, fnd)
}

// The optional body overrides the priority (default from severity), tags the
// repo, and can force past the sustain gate.
func (s *Server) handlePromoteFinding(w http.ResponseWriter, r *http.Request) {
	id, ok := parseFindingParam(w, r)
	if !ok {
		return
	}
	var body struct {
		Priority string `json:"priority"`
		Repo     string `json:"repo"`
		Force    bool   `json:"force"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, r, http.StatusBadRequest, "decode promote", err)
			return
		}
	}
	fnd, t, err := s.work.PromoteFindingToTicket(r.Context(), id, body.Priority, body.Repo, body.Force)
	if err != nil {
		writeError(w, r, findingStatusCode(err), "promote finding", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"finding": fnd, "ticket": t})
}

func (s *Server) handleDismissFinding(w http.ResponseWriter, r *http.Request) {
	id, ok := parseFindingParam(w, r)
	if !ok {
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode dismiss", err)
		return
	}
	fnd, err := s.work.DismissFinding(r.Context(), id, body.Reason)
	if err != nil {
		writeError(w, r, findingStatusCode(err), "dismiss finding", err)
		return
	}
	writeJSON(w, http.StatusOK, fnd)
}

func isTrue(v string) bool { return v == "1" || v == "true" }

func parseFindingParam(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "parse finding id", err)
		return 0, false
	}
	return id, true
}

func findingStatusCode(err error) int {
	if errors.Is(err, work.ErrFindingNotFound) || errors.Is(err, work.ErrTicketNotFound) {
		return http.StatusNotFound
	}
	return http.StatusBadRequest
}
