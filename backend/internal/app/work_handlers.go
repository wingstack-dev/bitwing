package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func (s *Server) handleCreateTicket(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title           string   `json:"title"`
		Body            string   `json:"body"`
		Status          string   `json:"status"`
		Priority        string   `json:"priority"`
		Effort          string   `json:"effort"`
		Repo            string   `json:"repo"`
		Labels          []string `json:"labels"`
		Due             string   `json:"due_at"`
		WorkflowKey     string   `json:"workflow_key"`
		WorkflowVersion int      `json:"workflow_version"`
		WorkflowState   string   `json:"workflow_state"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode ticket", err)
		return
	}
	if err := work.ValidateCreateBody(body.Body); err != nil {
		writeError(w, r, http.StatusBadRequest, "validate ticket body", err)
		return
	}
	t := work.Ticket{
		Title: body.Title, Body: body.Body, Status: body.Status, Priority: body.Priority,
		Effort: body.Effort, Repo: body.Repo, Labels: body.Labels,
		WorkflowKey: body.WorkflowKey, WorkflowVersion: body.WorkflowVersion, WorkflowState: body.WorkflowState,
	}
	if strings.TrimSpace(body.Due) != "" {
		d, err := work.ParseDueDate(body.Due)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "parse due date", err)
			return
		}
		t.DueAt = &d
	}
	created, err := s.work.CreateTicket(r.Context(), t)
	if err != nil {
		writeError(w, r, ticketStatusCode(err), "create ticket", err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleQueue(w http.ResponseWriter, r *http.Request) {
	tickets, err := s.work.Queue(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "queue", err)
		return
	}
	writeJSON(w, http.StatusOK, tickets)
}

type ticketResponse struct {
	work.Ticket
	Escalation *work.Escalation `json:"escalation,omitempty"`
	Comments   []work.Comment   `json:"comments,omitempty"`
	Blocks     []work.Ticket    `json:"blocks,omitempty"`
	Blockers   []work.Ticket    `json:"blockers,omitempty"`
	Relates    []work.Ticket    `json:"relates,omitempty"`
	// Ext carries each consumer's namespaced facts through unread; see
	// internal/work/ext.go for why the dashboard may never do more than render
	// a link or raw data.
	Ext map[string]json.RawMessage `json:"ext,omitempty"`
}

// handleGetTicket serves one ticket with the links, comments and namespaced
// extension facts a detail view needs.
//
//bitwing:mirrors ticket show
func (s *Server) handleGetTicket(w http.ResponseWriter, r *http.Request) {
	id, err := s.work.ResolveTicketKey(r.Context(), r.PathValue("key"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "parse ticket key", err)
		return
	}
	t, err := s.work.GetTicket(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "get ticket", err)
		return
	}
	comments, err := s.work.ListComments(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "list comments", err)
		return
	}
	blocks, err := s.work.Blocks(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "list blocks", err)
		return
	}
	blockedBy, err := s.work.BlockedBy(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "list blocked-by", err)
		return
	}
	relates, err := s.work.Relates(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "list relates", err)
		return
	}
	duplicates, err := s.work.DuplicatesOf(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "list duplicates", err)
		return
	}
	t.Duplicates = duplicates
	awaiting, err := s.work.TicketAwaiting(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "compute awaiting-human state", err)
		return
	}
	t.Awaiting = awaiting
	ext, err := s.work.ExtMap(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "list extension fields", err)
		return
	}
	var escalation *work.Escalation
	if open, ok, err := s.work.OpenEscalation(r.Context(), id); err != nil {
		writeError(w, r, http.StatusInternalServerError, "read open escalation", err)
		return
	} else if ok {
		escalation = &open
	}
	sc := work.ScoreTicket(t, blocks, time.Now())
	t.Score = &sc
	resp := ticketResponse{
		Ticket: t, Escalation: escalation, Comments: comments,
		Blocks: blocks, Blockers: blockedBy, Relates: relates, Ext: ext,
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleLinkTicket(w http.ResponseWriter, r *http.Request) {
	from, ok := s.parseTicketParam(w, r)
	if !ok {
		return
	}
	var body struct {
		Target string `json:"target"`
		Type   string `json:"type"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode link", err)
		return
	}
	to, err := s.work.ResolveTicketKey(r.Context(), body.Target)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "parse target key", err)
		return
	}
	link, err := s.work.LinkTickets(r.Context(), from, to, body.Type)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "link tickets", err)
		return
	}
	writeJSON(w, http.StatusCreated, link)
}

func (s *Server) handleUnlinkTicket(w http.ResponseWriter, r *http.Request) {
	from, ok := s.parseTicketParam(w, r)
	if !ok {
		return
	}
	to, err := s.work.ResolveTicketKey(r.Context(), r.URL.Query().Get("target"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "parse target key", err)
		return
	}
	if err := s.work.UnlinkTickets(r.Context(), from, to, r.URL.Query().Get("type")); err != nil {
		writeError(w, r, http.StatusBadRequest, "unlink tickets", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCloseTicket(w http.ResponseWriter, r *http.Request) {
	id, ok := s.parseTicketParam(w, r)
	if !ok {
		return
	}
	var body struct {
		DuplicateOf string `json:"duplicate_of"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode close", err)
		return
	}
	targetID, err := s.work.ResolveTicketKey(r.Context(), body.DuplicateOf)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "parse duplicate target", err)
		return
	}
	t, err := s.work.CloseAsDuplicate(r.Context(), id, targetID, ticketActor(r))
	if err != nil {
		writeError(w, r, ticketStatusCode(err), "close ticket", err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) parseTicketParam(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := s.work.ResolveTicketKey(r.Context(), r.PathValue("key"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "parse ticket key", err)
		return 0, false
	}
	return id, true
}

func ticketActor(r *http.Request) string {
	if a := strings.TrimSpace(r.Header.Get("X-Bitwing-Actor")); a != "" {
		return a
	}
	return "web"
}

func ticketStatusCode(err error) int {
	if errors.Is(err, work.ErrTicketNotFound) || errors.Is(err, work.ErrGroupNotFound) {
		return http.StatusNotFound
	}
	return http.StatusBadRequest
}

// handlePatchTicket applies a partial ticket update. authorized_by rides the
// status transition event; without a status change it is inert.
func (s *Server) handlePatchTicket(w http.ResponseWriter, r *http.Request) {
	id, ok := s.parseTicketParam(w, r)
	if !ok {
		return
	}
	var body struct {
		Title        *string `json:"title"`
		Body         *string `json:"body"`
		Status       *string `json:"status"`
		Priority     *string `json:"priority"`
		Effort       *string `json:"effort"`
		Repo         *string `json:"repo"`
		Group        *string `json:"group"`
		Rank         *int    `json:"rank"`
		Defer        *string `json:"defer_reason"`
		Cancel       *string `json:"cancel_reason"`
		Due          *string `json:"due_at"`
		Acknowledged *bool   `json:"acknowledged"`
		AuthorizedBy string  `json:"authorized_by"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode ticket patch", err)
		return
	}
	actor := ticketActor(r)
	hasFieldUpdate := body.Title != nil || body.Body != nil || body.Status != nil ||
		body.Priority != nil || body.Effort != nil || body.Repo != nil ||
		body.Defer != nil || body.Cancel != nil || body.Due != nil || body.Acknowledged != nil
	if body.Group != nil && (hasFieldUpdate || body.Rank != nil) {
		writeError(w, r, http.StatusBadRequest, "update ticket", errors.New("group cannot be combined with other ticket fields"))
		return
	}
	if body.Rank != nil && *body.Rank > 0 && hasFieldUpdate {
		writeError(w, r, http.StatusBadRequest, "update ticket", errors.New("positive rank cannot be combined with other ticket fields"))
		return
	}
	// safety: a positive rank is an ordered insert that cascades the queue, so
	// it goes through the rerank path; a zero-or-clear rank rides the field
	// update.
	rankUpdate := body.Rank
	if body.Rank != nil && *body.Rank > 0 {
		rankUpdate = nil
	}
	t, err := s.work.UpdateTicket(r.Context(), id, work.TicketUpdate{
		Title: body.Title, Body: body.Body, Status: body.Status,
		Priority: body.Priority, Effort: body.Effort, Repo: body.Repo,
		Rank: rankUpdate, Defer: body.Defer, Cancel: body.Cancel, Due: body.Due, Ack: body.Acknowledged,
		AuthorizedBy: body.AuthorizedBy,
	}, actor)
	if err != nil {
		writeError(w, r, ticketStatusCode(err), "update ticket", err)
		return
	}
	if body.Rank != nil && *body.Rank > 0 {
		if t, err = s.work.RerankTicket(r.Context(), id, work.RerankSpec{At: *body.Rank}, actor); err != nil {
			writeError(w, r, ticketStatusCode(err), "rerank ticket", err)
			return
		}
	}
	if body.Group != nil {
		if *body.Group == "" {
			err = s.work.RemoveTicketFromGroup(r.Context(), id, actor)
		} else {
			var gid int64
			gid, err = work.ParseGroupKey(*body.Group)
			if err == nil {
				err = s.work.AddTicketToGroup(r.Context(), gid, id, actor)
			}
		}
		if err != nil {
			writeError(w, r, ticketStatusCode(err), "update ticket group", err)
			return
		}
		if t, err = s.work.GetTicket(r.Context(), id); err != nil {
			writeError(w, r, http.StatusInternalServerError, "get ticket", err)
			return
		}
	}
	writeJSON(w, http.StatusOK, t)
}

// A ticket with no report yet is a 404: the resource is the report.
func (s *Server) handleTicketReport(w http.ResponseWriter, r *http.Request) {
	id, ok := s.parseTicketParam(w, r)
	if !ok {
		return
	}
	if _, err := s.work.GetTicket(r.Context(), id); err != nil {
		writeError(w, r, http.StatusNotFound, "get ticket", err)
		return
	}
	report, found, err := s.work.LatestReport(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "read closing report", err)
		return
	}
	if !found {
		writeError(w, r, http.StatusNotFound, "read closing report",
			fmt.Errorf("%s has no closing report yet", work.TicketKey(id)))
		return
	}
	writeJSON(w, http.StatusOK, report)
}

// handleAcknowledgeTickets takes {"all":true} or {"keys":[...]}, and counts only
// what this call newly marked, so repeating it is a harmless zero.
func (s *Server) handleAcknowledgeTickets(w http.ResponseWriter, r *http.Request) {
	var body struct {
		All  bool     `json:"all"`
		Keys []string `json:"keys"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode acknowledge request", err)
		return
	}
	switch {
	case body.All && len(body.Keys) > 0:
		writeError(w, r, http.StatusBadRequest, "acknowledge tickets",
			fmt.Errorf(`"all" and "keys" are mutually exclusive; pass one`))
		return
	case !body.All && len(body.Keys) == 0:
		writeError(w, r, http.StatusBadRequest, "acknowledge tickets",
			fmt.Errorf(`pass "all": true or a non-empty "keys" list`))
		return
	}
	var ids []int64
	for _, k := range body.Keys {
		id, err := s.work.ResolveTicketKey(r.Context(), k)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "parse ticket key", err)
			return
		}
		ids = append(ids, id)
	}
	n, err := s.work.AcknowledgeDone(r.Context(), ids)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "acknowledge tickets", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"acknowledged": n})
}

func (s *Server) handleAddTicketComment(w http.ResponseWriter, r *http.Request) {
	id, ok := s.parseTicketParam(w, r)
	if !ok {
		return
	}
	var body struct {
		Author string `json:"author"`
		Body   string `json:"body"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode comment", err)
		return
	}
	if body.Author == "" {
		body.Author = "web"
	}
	c, err := s.work.AddComment(r.Context(), id, body.Author, body.Body)
	if err != nil {
		writeError(w, r, ticketStatusCode(err), "add comment", err)
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

func (s *Server) handleTicketLabels(w http.ResponseWriter, r *http.Request) {
	id, ok := s.parseTicketParam(w, r)
	if !ok {
		return
	}
	var body struct {
		Add    []string `json:"add"`
		Remove []string `json:"remove"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode labels", err)
		return
	}
	if _, err := s.work.GetTicket(r.Context(), id); err != nil {
		writeError(w, r, http.StatusNotFound, "get ticket", err)
		return
	}
	if err := s.work.AddLabels(r.Context(), id, body.Add...); err != nil {
		writeError(w, r, http.StatusInternalServerError, "add labels", err)
		return
	}
	for _, l := range body.Remove {
		if err := s.work.RemoveLabel(r.Context(), id, l); err != nil {
			writeError(w, r, http.StatusInternalServerError, "remove label", err)
			return
		}
	}
	t, err := s.work.GetTicket(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "get ticket", err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

type workSummary struct {
	Counts         map[string]int `json:"counts"`
	Open           int            `json:"open"`
	OpenByPriority map[string]int `json:"open_by_priority"`
	DoneLast7d     int            `json:"done_last_7d"`
	CreatedLast7d  int            `json:"created_last_7d"`
	Urgent         []work.Ticket  `json:"urgent"`
	RecentDone     []work.Ticket  `json:"recent_done"`
}

func isOpen(t work.Ticket) bool {
	return !t.Terminal()
}

func (s *Server) handleWorkSummary(w http.ResponseWriter, r *http.Request) {
	tickets, err := s.work.ListTickets(r.Context(), work.TicketFilter{All: true, Snooze: work.SnoozeAll})
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "list tickets", err)
		return
	}
	weekAgo := time.Now().UTC().AddDate(0, 0, -7)
	sum := workSummary{
		Counts:         map[string]int{},
		OpenByPriority: map[string]int{},
		Urgent:         []work.Ticket{},
		RecentDone:     []work.Ticket{},
	}
	for _, t := range tickets {
		if t.EffectiveSnoozedUntil == nil || !isOpen(t) {
			sum.Counts[t.Status]++
		}
		if t.CreatedAt.After(weekAgo) {
			sum.CreatedLast7d++
		}
		if t.UsesDefaultWorkflow() && t.Status == work.StatusDone && t.UpdatedAt.After(weekAgo) {
			sum.DoneLast7d++
			sum.RecentDone = append(sum.RecentDone, t)
		}
		if t.EffectiveSnoozedUntil != nil || !isOpen(t) {
			continue
		}
		sum.Open++
		sum.OpenByPriority[t.Priority]++
		if t.Priority == "P0" || t.Priority == "P1" {
			sum.Urgent = append(sum.Urgent, t)
		}
	}
	sort.Slice(sum.Urgent, func(i, j int) bool {
		if sum.Urgent[i].Priority != sum.Urgent[j].Priority {
			return sum.Urgent[i].Priority < sum.Urgent[j].Priority
		}
		return sum.Urgent[i].ID < sum.Urgent[j].ID
	})
	sort.Slice(sum.RecentDone, func(i, j int) bool {
		return sum.RecentDone[i].UpdatedAt.After(sum.RecentDone[j].UpdatedAt)
	})
	if len(sum.RecentDone) > 10 {
		sum.RecentDone = sum.RecentDone[:10]
	}
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	results, err := s.work.Search(r.Context(), r.URL.Query().Get("q"))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "search", err)
		return
	}
	writeJSON(w, http.StatusOK, results)
}

func (s *Server) handleTicketRevisions(w http.ResponseWriter, r *http.Request) {
	id, ok := s.parseTicketParam(w, r)
	if !ok {
		return
	}
	revs, err := s.work.ListRevisions(r.Context(), "ticket", work.TicketKey(id))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "list revisions", err)
		return
	}
	writeJSON(w, http.StatusOK, revs)
}

func (s *Server) handleTicketTimeline(w http.ResponseWriter, r *http.Request) {
	id, ok := s.parseTicketParam(w, r)
	if !ok {
		return
	}
	if _, err := s.work.GetTicket(r.Context(), id); err != nil {
		writeError(w, r, http.StatusNotFound, "get ticket", err)
		return
	}
	entries, err := s.work.TicketTimeline(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "build ticket timeline", err)
		return
	}
	writeJSON(w, http.StatusOK, entries)
}

func (s *Server) handleListGroups(w http.ResponseWriter, r *http.Request) {
	if err := work.ValidateSnoozeFilter(work.SnoozeFilter(r.URL.Query().Get("snooze"))); err != nil {
		writeError(w, r, http.StatusBadRequest, "list groups", err)
		return
	}
	roots, err := s.work.GroupRoots(r.Context(), work.GroupFilter{IncludeCancelled: true, Snooze: work.SnoozeFilter(r.URL.Query().Get("snooze"))})
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "list groups", err)
		return
	}
	writeJSON(w, http.StatusOK, roots)
}

// handleGetGroup serves one group with its tickets and children.
//
//bitwing:mirrors group show
func (s *Server) handleGetGroup(w http.ResponseWriter, r *http.Request) {
	id, err := work.ParseGroupKey(r.PathValue("key"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "parse group key", err)
		return
	}
	node, err := s.work.GroupTree(r.Context(), id, true)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "get group", err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}

// handleCreateGroup creates a group in triage, the state `group create` also
// starts one in. A parent key is resolved before the write so an unknown parent
// is refused rather than silently dropped.
func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title       string   `json:"title"`
		Description string   `json:"description"`
		Repo        string   `json:"repo"`
		Parent      string   `json:"parent"`
		Labels      []string `json:"labels"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode group", err)
		return
	}
	group := work.Group{
		Title: body.Title, Description: body.Description,
		Repo: body.Repo, Labels: body.Labels,
	}
	if strings.TrimSpace(body.Parent) != "" {
		parent, err := work.ParseGroupKey(body.Parent)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "parse parent group key", err)
			return
		}
		group.ParentID = parent
	}
	created, err := s.work.CreateGroup(r.Context(), group)
	if err != nil {
		writeError(w, r, ticketStatusCode(err), "create group", err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

// handlePatchGroup replaces the full label set when labels is present.
func (s *Server) handlePatchGroup(w http.ResponseWriter, r *http.Request) {
	id, err := work.ParseGroupKey(r.PathValue("key"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "parse group key", err)
		return
	}
	var body struct {
		Title       *string   `json:"title"`
		Description *string   `json:"description"`
		Repo        *string   `json:"repo"`
		Labels      *[]string `json:"labels"`
		Status      *string   `json:"status"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode group patch", err)
		return
	}
	group, err := s.work.UpdateGroup(r.Context(), id, work.GroupUpdate{
		Title: body.Title, Description: body.Description,
		Repo: body.Repo, Labels: body.Labels, Status: body.Status,
	})
	if err != nil {
		writeError(w, r, ticketStatusCode(err), "update group", err)
		return
	}
	writeJSON(w, http.StatusOK, group)
}

func (s *Server) handleGroupTickets(w http.ResponseWriter, r *http.Request) {
	id, err := work.ParseGroupKey(r.PathValue("key"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "parse group key", err)
		return
	}
	var body struct {
		Add    []string `json:"add"`
		Remove []string `json:"remove"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "decode group tickets", err)
		return
	}
	if _, err := s.work.GetGroup(r.Context(), id); err != nil {
		writeError(w, r, http.StatusNotFound, "get group", err)
		return
	}
	resolve := func(keys []string) ([]int64, error) {
		ids := make([]int64, 0, len(keys))
		for _, key := range keys {
			tid, err := s.work.ResolveTicketKey(r.Context(), key)
			if err != nil {
				return nil, err
			}
			ids = append(ids, tid)
		}
		return ids, nil
	}
	addIDs, err := resolve(body.Add)
	if err != nil {
		writeError(w, r, ticketStatusCode(err), "resolve ticket", err)
		return
	}
	removeIDs, err := resolve(body.Remove)
	if err != nil {
		writeError(w, r, ticketStatusCode(err), "resolve ticket", err)
		return
	}
	if err := s.work.UpdateGroupTickets(r.Context(), id, addIDs, removeIDs, ticketActor(r)); err != nil {
		writeError(w, r, ticketStatusCode(err), "update group tickets", err)
		return
	}
	node, err := s.work.GroupTree(r.Context(), id, true)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "get group", err)
		return
	}
	writeJSON(w, http.StatusOK, node)
}
