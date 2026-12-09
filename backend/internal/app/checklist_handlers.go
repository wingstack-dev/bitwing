package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func checklistError(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusBadRequest
	if errors.Is(err, work.ErrChecklistNotFound) {
		status = http.StatusNotFound
	} else if errors.Is(err, work.ErrChecklistConflict) {
		status = http.StatusConflict
	}
	writeError(w, r, status, "workflow", err)
}

func decodeChecklist(w http.ResponseWriter, r *http.Request, body any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(body); err != nil {
		checklistError(w, r, err)
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("expected one JSON object")
		}
		checklistError(w, r, err)
		return false
	}
	return true
}

func checklistRunID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := work.ParseChecklistRunKey(r.PathValue("id"))
	if err != nil {
		checklistError(w, r, err)
		return 0, false
	}
	return id, true
}

func checklistInt(r *http.Request, key string) (int, error) {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s must be a nonnegative integer", key)
	}
	return n, nil
}

func (s *Server) handleListChecklistDefinitions(w http.ResponseWriter, r *http.Request) {
	defs, err := s.work.ListChecklists(r.Context())
	if err != nil {
		checklistError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, defs)
}

func (s *Server) handlePublishChecklist(w http.ResponseWriter, r *http.Request) {
	var input work.ChecklistPublish
	if !decodeChecklist(w, r, &input) {
		return
	}
	def, err := s.work.PublishChecklist(r.Context(), input)
	if err != nil {
		checklistError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, def)
}

func (s *Server) handleGetChecklistDefinition(w http.ResponseWriter, r *http.Request) {
	version, err := checklistInt(r, "version")
	if err != nil {
		checklistError(w, r, err)
		return
	}
	def, err := s.work.GetChecklist(r.Context(), r.PathValue("name"), version)
	if err != nil {
		checklistError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, def)
}

func (s *Server) handleStartChecklistRun(w http.ResponseWriter, r *http.Request) {
	var input work.ChecklistStart
	if !decodeChecklist(w, r, &input) {
		return
	}
	run, err := s.work.StartChecklistRun(r.Context(), input)
	if err != nil {
		checklistError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, run)
}

func (s *Server) handleListChecklistRuns(w http.ResponseWriter, r *http.Request) {
	page, err := checklistInt(r, "page")
	if err != nil {
		checklistError(w, r, err)
		return
	}
	limit, err := checklistInt(r, "limit")
	if err != nil {
		checklistError(w, r, err)
		return
	}
	q := r.URL.Query()
	result, err := s.work.PageChecklistRuns(r.Context(), work.ChecklistRunFilter{Name: q.Get("name"), Status: q.Get("status"), Repo: q.Get("repo"), Query: q.Get("q"), Page: page, Limit: limit})
	if err != nil {
		checklistError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleGetChecklistRun(w http.ResponseWriter, r *http.Request) {
	id, ok := checklistRunID(w, r)
	if !ok {
		return
	}
	run, err := s.work.GetChecklistRun(r.Context(), id)
	if err != nil {
		checklistError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) handleNextChecklistStep(w http.ResponseWriter, r *http.Request) {
	id, ok := checklistRunID(w, r)
	if !ok {
		return
	}
	next, err := s.work.NextChecklistStep(r.Context(), id)
	if err != nil {
		checklistError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, next)
}

func (s *Server) handleUpdateChecklistStep(w http.ResponseWriter, r *http.Request) {
	id, ok := checklistRunID(w, r)
	if !ok {
		return
	}
	var input work.ChecklistStepUpdate
	if !decodeChecklist(w, r, &input) {
		return
	}
	run, err := s.work.UpdateChecklistStep(r.Context(), id, r.PathValue("key"), input)
	if err != nil {
		checklistError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) handleFinishChecklistRun(w http.ResponseWriter, r *http.Request) {
	id, ok := checklistRunID(w, r)
	if !ok {
		return
	}
	var input work.ChecklistFinish
	if !decodeChecklist(w, r, &input) {
		return
	}
	run, err := s.work.FinishChecklistRun(r.Context(), id, input)
	if err != nil {
		checklistError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) handleCancelChecklistRun(w http.ResponseWriter, r *http.Request) {
	id, ok := checklistRunID(w, r)
	if !ok {
		return
	}
	var input work.ChecklistCancel
	if !decodeChecklist(w, r, &input) {
		return
	}
	run, err := s.work.CancelChecklistRun(r.Context(), id, input)
	if err != nil {
		checklistError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}
