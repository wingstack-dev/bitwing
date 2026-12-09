package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/config"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// The database is fresh and seeded with one ticket.
func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	db := filepath.Join(t.TempDir(), "test.db")
	t.Setenv("BITWING_DB", db)

	ctx := context.Background()
	seed, err := work.Open(ctx, work.DBPath())
	if err != nil {
		t.Fatalf("open seed store: %v", err)
	}
	_, err = seed.CreateTicket(ctx, work.Ticket{Title: "seeded", Priority: "P1", Labels: []string{"api"}})
	if err != nil {
		t.Fatalf("seed ticket: %v", err)
	}
	if err := seed.Close(); err != nil {
		t.Fatalf("close seed store: %v", err)
	}

	srv, err := NewServer(ctx, config.Config{
		HTTPAddr:     ":0",
		DatabasePath: db,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewServer(srv.buildRouter())
	t.Cleanup(ts.Close)
	return ts
}

// The store is a fresh, empty database.
func newTokenServer(t *testing.T, token string) *httptest.Server {
	t.Helper()
	db := filepath.Join(t.TempDir(), "test.db")
	t.Setenv("BITWING_DB", db)

	srv, err := NewServer(context.Background(), config.Config{
		HTTPAddr:     ":0",
		DatabasePath: db,
		APIToken:     token,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewServer(srv.buildRouter())
	t.Cleanup(ts.Close)
	return ts
}

func TestAPITokenGate(t *testing.T) {
	ts := newTokenServer(t, "s3cret")
	client := ts.Client()

	get := func(path, auth string) int {
		req, err := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	if code := get("/api/work/tickets", ""); code != http.StatusUnauthorized {
		t.Errorf("no token: status = %d, want 401", code)
	}
	if code := get("/api/work/tickets", "Bearer wrong"); code != http.StatusUnauthorized {
		t.Errorf("wrong token: status = %d, want 401", code)
	}
	if code := get("/api/work/tickets", "Bearer s3cret"); code != http.StatusOK {
		t.Errorf("correct token: status = %d, want 200", code)
	}
	if code := get("/healthz", ""); code != http.StatusOK {
		t.Errorf("healthz without token: status = %d, want 200", code)
	}
}

func TestNoTokenLeavesAPIOpen(t *testing.T) {
	ts := newTestServer(t)
	var page work.TicketPage
	if code := getJSON(t, ts.URL+"/api/work/tickets", &page); code != http.StatusOK {
		t.Errorf("unguarded API: status = %d, want 200", code)
	}
}

func getJSON(t *testing.T, url string, v any) int {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatalf("decode %s: %v", url, err)
	}
	return resp.StatusCode
}

func TestWorkAPI(t *testing.T) {
	ts := newTestServer(t)

	var page work.TicketPage
	if code := getJSON(t, ts.URL+"/api/work/tickets", &page); code != http.StatusOK {
		t.Fatalf("list tickets status = %d", code)
	}
	if len(page.Tickets) != 1 || page.Tickets[0].Key != "BW-1" || page.Tickets[0].Priority != "P1" {
		t.Errorf("tickets = %+v", page.Tickets)
	}

	var ticket struct {
		work.Ticket
		Comments []work.Comment `json:"comments"`
	}
	if code := getJSON(t, ts.URL+"/api/work/tickets/BW-1", &ticket); code != http.StatusOK {
		t.Fatalf("get ticket status = %d", code)
	}
	if ticket.Title != "seeded" {
		t.Errorf("ticket = %+v", ticket)
	}

	var missing map[string]string
	if code := getJSON(t, ts.URL+"/api/work/tickets/BW-99", &missing); code != http.StatusNotFound {
		t.Errorf("missing ticket status = %d, want 404", code)
	}

	var groups []work.GroupNode
	if code := getJSON(t, ts.URL+"/api/work/groups", &groups); code != http.StatusOK {
		t.Errorf("list groups status = %d", code)
	}
}

func TestWorkSummary(t *testing.T) {
	ts := newTestServer(t)

	var sum struct {
		Counts        map[string]int `json:"counts"`
		CreatedLast7d int            `json:"created_last_7d"`
		Urgent        []work.Ticket  `json:"urgent"`
	}
	if code := getJSON(t, ts.URL+"/api/work/summary", &sum); code != http.StatusOK {
		t.Fatalf("summary status = %d", code)
	}
	if sum.Counts["triage"] != 1 || sum.CreatedLast7d != 1 {
		t.Errorf("summary counts = %+v created=%d", sum.Counts, sum.CreatedLast7d)
	}
	if len(sum.Urgent) != 1 || sum.Urgent[0].Key != "BW-1" {
		t.Errorf("urgent = %+v, want the seeded P1 ticket", sum.Urgent)
	}
}

func TestTicketSearchParam(t *testing.T) {
	ts := newTestServer(t)

	var page work.TicketPage
	if code := getJSON(t, ts.URL+"/api/work/tickets?q=seeded", &page); code != http.StatusOK {
		t.Fatalf("search status = %d", code)
	}
	if len(page.Tickets) != 1 {
		t.Errorf("q=seeded returned %d tickets, want 1", len(page.Tickets))
	}
	if code := getJSON(t, ts.URL+"/api/work/tickets?q=nomatch", &page); code != http.StatusOK {
		t.Fatalf("search status = %d", code)
	}
	if len(page.Tickets) != 0 {
		t.Errorf("q=nomatch returned %d tickets, want 0", len(page.Tickets))
	}
}

func TestTicketListRefusesRemovedOwnerFilter(t *testing.T) {
	ts := newTestServer(t)

	var body map[string]string
	if code := getJSON(t, ts.URL+"/api/work/tickets?owner=alice", &body); code != http.StatusBadRequest {
		t.Fatalf("removed owner filter status = %d, want 400", code)
	}
	if !strings.Contains(body["error"], "unknown query parameter") {
		t.Fatalf("removed owner filter error = %q, want unknown parameter", body["error"])
	}
}

func sendJSON(t *testing.T, method, url string, payload, out any) int {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(method, url, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatalf("decode %s: %v", url, err)
		}
	}
	return resp.StatusCode
}

func TestTicketWriteEndpoints(t *testing.T) {
	ts := newTestServer(t)

	var updated work.Ticket
	code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/tickets/BW-1",
		map[string]string{"title": "renamed", "status": "ready"}, &updated)
	if code != http.StatusOK {
		t.Fatalf("patch status = %d", code)
	}
	if updated.Title != "renamed" || updated.Status != "ready" {
		t.Errorf("updated = %+v", updated)
	}
	if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/tickets/BW-1",
		map[string]any{"title": "partial", "group": "G-999"}, nil); code != http.StatusBadRequest {
		t.Errorf("mixed group patch = %d, want 400", code)
	}
	if code := sendJSON(t, http.MethodGet, ts.URL+"/api/work/tickets/BW-1", nil, &updated); code != http.StatusOK || updated.Title != "renamed" {
		t.Fatalf("mixed group patch changed ticket: code=%d ticket=%+v", code, updated)
	}
	if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/tickets/BW-1",
		map[string]any{"title": "partial", "rank": 1}, nil); code != http.StatusBadRequest {
		t.Errorf("mixed positive-rank patch = %d, want 400", code)
	}

	if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/tickets/BW-1",
		map[string]string{"status": "bogus"}, nil); code != http.StatusBadRequest {
		t.Errorf("invalid status patch = %d, want 400", code)
	}
	if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/tickets/BW-99",
		map[string]string{"title": "x"}, nil); code != http.StatusNotFound {
		t.Errorf("missing ticket patch = %d, want 404", code)
	}
	for _, field := range []string{"aliases", "session_group_id", "base_anchor", "owner"} {
		if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/tickets/BW-1",
			map[string]any{field: "old"}, nil); code != http.StatusBadRequest {
			t.Errorf("removed ticket field %s status = %d, want 400", field, code)
		}
	}

	var comment work.Comment
	code = sendJSON(t, http.MethodPost, ts.URL+"/api/work/tickets/BW-1/comments",
		map[string]string{"body": "from the ui"}, &comment)
	if code != http.StatusCreated || comment.Author != "web" || comment.Body != "from the ui" {
		t.Errorf("comment = %d %+v", code, comment)
	}

	var labeled work.Ticket
	code = sendJSON(t, http.MethodPost, ts.URL+"/api/work/tickets/BW-1/labels",
		map[string]any{"add": []string{"frontend"}, "remove": []string{"api"}}, &labeled)
	if code != http.StatusOK {
		t.Fatalf("labels status = %d", code)
	}
	if len(labeled.Labels) != 1 || labeled.Labels[0] != "frontend" {
		t.Errorf("labels = %v, want [frontend]", labeled.Labels)
	}
}

func TestCreateTicketEndpoint(t *testing.T) {
	ts := newTestServer(t)

	body := "## Summary\nthing\n\n## What\nbuild it\n\n## Why\nvalue"
	var created work.Ticket
	code := sendJSON(t, http.MethodPost, ts.URL+"/api/work/tickets",
		map[string]any{
			"title": "from the ui", "body": body, "priority": "P1",
			"effort": "S", "status": "ready",
			"repo": "bitwing", "labels": []string{"ui"}, "due_at": "2026-03-01",
		}, &created)
	if code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201", code)
	}
	if created.Key == "" || created.Title != "from the ui" || created.Priority != "P1" {
		t.Errorf("created = %+v", created)
	}
	if created.Effort != "S" || created.Repo != "bitwing" {
		t.Errorf("created fields = %+v", created)
	}
	if len(created.Labels) != 1 || created.Labels[0] != "ui" {
		t.Errorf("labels = %v, want [ui]", created.Labels)
	}
	if created.DueAt == nil || created.DueAt.Format(work.DateLayout) != "2026-03-01" {
		t.Errorf("due_at = %v, want 2026-03-01", created.DueAt)
	}

	var titleOnly work.Ticket
	if code := sendJSON(t, http.MethodPost, ts.URL+"/api/work/tickets",
		map[string]any{"title": "quick capture"}, &titleOnly); code != http.StatusCreated {
		t.Fatalf("title-only create status = %d, want 201", code)
	}
	if titleOnly.Status != "triage" || titleOnly.Priority != "P2" {
		t.Errorf("title-only defaults = %+v, want triage/P2", titleOnly)
	}
	if titleOnly.Turn != work.TurnAgent {
		t.Fatalf("a fresh ticket waits on the agent, got turn %q", titleOnly.Turn)
	}

	if code := sendJSON(t, http.MethodPost, ts.URL+"/api/work/tickets", map[string]any{
		"title": "risky change", "requires_review": true,
		"requires_unit_tests": true, "requires_integration_tests": true,
	}, nil); code != http.StatusBadRequest {
		t.Fatalf("create with removed gate fields = %d, want 400", code)
	}
	if code := sendJSON(t, http.MethodPost, ts.URL+"/api/work/tickets",
		map[string]any{"title": "retired dispatcher", "owner": "codex"}, nil); code != http.StatusBadRequest {
		t.Fatalf("create with removed owner = %d, want 400", code)
	}

	if code := sendJSON(t, http.MethodPost, ts.URL+"/api/work/tickets",
		map[string]any{"title": "x", "body": "## Summary\nonly a summary"}, nil); code != http.StatusBadRequest {
		t.Errorf("incomplete body = %d, want 400", code)
	}

	if code := sendJSON(t, http.MethodPost, ts.URL+"/api/work/tickets",
		map[string]any{"title": ""}, nil); code != http.StatusBadRequest {
		t.Errorf("blank title = %d, want 400", code)
	}

	if code := sendJSON(t, http.MethodPost, ts.URL+"/api/work/tickets",
		map[string]any{"title": "x", "priority": "P9"}, nil); code != http.StatusBadRequest {
		t.Errorf("bad priority = %d, want 400", code)
	}
}

func TestGroupEditAndMembershipEndpoints(t *testing.T) {
	ts := newTestServer(t)

	seed, err := work.Open(context.Background(), work.DBPath())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if _, err := seed.CreateGroup(context.Background(), work.Group{Title: "feature x", Repo: ""}); err != nil {
		t.Fatalf("seed group: %v", err)
	}
	other, err := seed.CreateGroup(context.Background(), work.Group{Title: "feature z", Repo: ""})
	if err != nil {
		t.Fatalf("seed second group: %v", err)
	}
	second, err := seed.CreateTicket(context.Background(), work.Ticket{Title: "second member"})
	if err != nil {
		t.Fatalf("seed second ticket: %v", err)
	}
	if err := seed.AddTicketToGroup(context.Background(), other.ID, second.ID, "test"); err != nil {
		t.Fatalf("seed second membership: %v", err)
	}
	_ = seed.Close()

	var updated work.Group
	code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/groups/G-1",
		map[string]any{"title": "feature y", "description": "collects y", "labels": []string{"Theme", "ux"}}, &updated)
	if code != http.StatusOK {
		t.Fatalf("patch group status = %d", code)
	}
	if updated.Title != "feature y" || updated.Description != "collects y" {
		t.Errorf("updated = %+v", updated)
	}
	if len(updated.Labels) != 2 || updated.Labels[0] != "theme" || updated.Labels[1] != "ux" {
		t.Errorf("labels = %v, want normalized [theme ux]", updated.Labels)
	}

	if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/groups/G-1",
		map[string]any{"title": ""}, nil); code != http.StatusBadRequest {
		t.Errorf("blank title patch = %d, want 400", code)
	}
	if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/groups/G-9",
		map[string]any{"title": "x"}, nil); code != http.StatusNotFound {
		t.Errorf("missing group patch = %d, want 404", code)
	}
	if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/groups/G-1",
		map[string]any{"type": "release"}, nil); code != http.StatusBadRequest {
		t.Errorf("removed group type status = %d, want 400", code)
	}

	var node work.GroupNode
	code = sendJSON(t, http.MethodPost, ts.URL+"/api/work/groups/G-1/tickets",
		map[string]any{"add": []string{"BW-1"}}, &node)
	if code != http.StatusOK {
		t.Fatalf("add member status = %d", code)
	}
	if len(node.Tickets) != 1 || node.Tickets[0].Key != "BW-1" {
		t.Errorf("members after add = %+v, want [BW-1]", node.Tickets)
	}

	// safety: decode into a fresh node: tickets is omitempty, so an emptied
	// membership would leave a reused struct's old slice in place.
	var emptied work.GroupNode
	code = sendJSON(t, http.MethodPost, ts.URL+"/api/work/groups/G-1/tickets",
		map[string]any{"remove": []string{"BW-1"}}, &emptied)
	if code != http.StatusOK {
		t.Fatalf("remove member status = %d", code)
	}
	if len(emptied.Tickets) != 0 {
		t.Errorf("members after remove = %+v, want none", emptied.Tickets)
	}

	if code := sendJSON(t, http.MethodPost, ts.URL+"/api/work/groups/G-9/tickets",
		map[string]any{"add": []string{"BW-1"}}, nil); code != http.StatusNotFound {
		t.Errorf("missing group membership = %d, want 404", code)
	}
	if code := sendJSON(t, http.MethodPost, ts.URL+"/api/work/groups/G-1/tickets",
		map[string]any{"add": []string{"BW-99"}}, nil); code != http.StatusNotFound {
		t.Errorf("missing ticket membership = %d, want 404", code)
	}
	if code := sendJSON(t, http.MethodPost, ts.URL+"/api/work/groups/G-1/tickets",
		map[string]any{"remove": []string{second.Key}}, nil); code != http.StatusBadRequest {
		t.Errorf("wrong-group removal = %d, want 400", code)
	}
	if code := sendJSON(t, http.MethodPost, ts.URL+"/api/work/groups/G-1/tickets",
		map[string]any{"add": []string{"BW-1", "BW-99"}}, nil); code != http.StatusNotFound {
		t.Errorf("partially invalid batch = %d, want 404", code)
	}
	check, err := work.Open(context.Background(), work.DBPath())
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer func() { _ = check.Close() }()
	gotFirst, err := check.TicketGroup(context.Background(), 1)
	if err != nil {
		t.Fatalf("read BW-1 group after failed batch: %v", err)
	}
	if gotFirst.ID != 0 {
		t.Fatal("failed batch partially added BW-1")
	}
	gotOther, err := check.TicketGroup(context.Background(), second.ID)
	if err != nil || gotOther.ID != other.ID {
		t.Fatalf("wrong-group removal changed %s membership: group=%+v err=%v", second.Key, gotOther, err)
	}
}

func TestCloseTicketAsDuplicateEndpoint(t *testing.T) {
	ts := newTestServer(t)

	seed, err := work.Open(context.Background(), work.DBPath())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if _, err := seed.CreateTicket(context.Background(), work.Ticket{Title: "dup", Priority: "P2"}); err != nil {
		t.Fatalf("seed dup: %v", err)
	}
	_ = seed.Close()

	var closed work.Ticket
	code := sendJSON(t, http.MethodPost, ts.URL+"/api/work/tickets/BW-2/close",
		map[string]string{"duplicate_of": "BW-1"}, &closed)
	if code != http.StatusOK {
		t.Fatalf("close status = %d", code)
	}
	if closed.Status != "cancelled" || closed.DuplicateOf != "BW-1" {
		t.Errorf("closed = %+v, want cancelled duplicate of BW-1", closed)
	}

	var survivor struct {
		work.Ticket
	}
	if code := sendJSON(t, http.MethodGet, ts.URL+"/api/work/tickets/BW-1", nil, &survivor); code != http.StatusOK {
		t.Fatalf("get survivor = %d", code)
	}
	if len(survivor.Duplicates) != 1 || survivor.Duplicates[0] != "BW-2" {
		t.Errorf("survivor duplicates = %v, want [BW-2]", survivor.Duplicates)
	}

	if code := sendJSON(t, http.MethodPost, ts.URL+"/api/work/tickets/BW-1/close",
		map[string]string{"duplicate_of": "BW-1"}, nil); code != http.StatusBadRequest {
		t.Errorf("self-duplicate = %d, want 400", code)
	}
}

func TestPatchTicketRank(t *testing.T) {
	ts := newTestServer(t)

	// safety: a fresh triage ticket carries no rank, so move it onto the ready
	// line first.
	if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/tickets/BW-1",
		map[string]any{"status": "ready"}, nil); code != http.StatusOK {
		t.Fatalf("patch status ready = %d", code)
	}

	var ranked work.Ticket
	if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/tickets/BW-1",
		map[string]any{"rank": 3}, &ranked); code != http.StatusOK {
		t.Fatalf("patch rank status = %d", code)
	}
	if ranked.Rank == nil || *ranked.Rank != 1 {
		t.Errorf("rank = %v, want 1 (dense normalization of a lone ranked ticket)", ranked.Rank)
	}

	var cleared work.Ticket
	if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/tickets/BW-1",
		map[string]any{"rank": 0}, &cleared); code != http.StatusOK {
		t.Fatalf("clear rank status = %d", code)
	}
	if cleared.Rank != nil {
		t.Errorf("rank = %v, want nil after clearing with 0", cleared.Rank)
	}

	// safety: rank spans the pending-action band, so an in_flight ticket can be
	// ranked.
	if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/tickets/BW-1",
		map[string]any{"status": "in_flight"}, nil); code != http.StatusOK {
		t.Fatalf("patch status status = %d", code)
	}
	var rerank work.Ticket
	if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/tickets/BW-1",
		map[string]any{"rank": 2}, &rerank); code != http.StatusOK {
		t.Fatalf("rank in_flight = %d, want 200", code)
	}
	if rerank.Rank == nil || *rerank.Rank != 1 {
		t.Errorf("rank = %v, want 1 on the only ranked in_flight ticket", rerank.Rank)
	}

	if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/tickets/BW-1",
		map[string]any{"status": "done"}, nil); code != http.StatusOK {
		t.Fatalf("patch status done = %d", code)
	}
	if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/tickets/BW-1",
		map[string]any{"rank": 2}, nil); code != http.StatusBadRequest {
		t.Errorf("rank terminal = %d, want 400", code)
	}
}

func TestPatchTicketDueDate(t *testing.T) {
	ts := newTestServer(t)

	var dated work.Ticket
	if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/tickets/BW-1",
		map[string]any{"due_at": "2026-02-14"}, &dated); code != http.StatusOK {
		t.Fatalf("patch due_at status = %d", code)
	}
	if dated.DueAt == nil || dated.DueAt.Format(work.DateLayout) != "2026-02-14" {
		t.Errorf("due_at = %v, want 2026-02-14", dated.DueAt)
	}

	var cleared work.Ticket
	if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/tickets/BW-1",
		map[string]any{"due_at": ""}, &cleared); code != http.StatusOK {
		t.Fatalf("clear due_at status = %d", code)
	}
	if cleared.DueAt != nil {
		t.Errorf("due_at = %v, want nil after clearing", cleared.DueAt)
	}

	if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/tickets/BW-1",
		map[string]any{"due_at": "not-a-date"}, nil); code != http.StatusBadRequest {
		t.Errorf("invalid due_at = %d, want 400", code)
	}
}

func TestTicketTimelineEndpoint(t *testing.T) {
	ts := newTestServer(t)

	if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/tickets/BW-1",
		map[string]string{"status": "ready"}, nil); code != http.StatusOK {
		t.Fatalf("patch status = %d", code)
	}
	if code := sendJSON(t, http.MethodPost, ts.URL+"/api/work/tickets/BW-1/comments",
		map[string]string{"body": "handing off"}, nil); code != http.StatusCreated {
		t.Fatalf("add comment = %d", code)
	}

	var entries []work.TimelineEntry
	if code := getJSON(t, ts.URL+"/api/work/tickets/BW-1/timeline", &entries); code != http.StatusOK {
		t.Fatalf("timeline status = %d", code)
	}

	var sawEvent, sawComment bool
	for _, e := range entries {
		switch e.Kind {
		case work.TimelineEvent:
			sawEvent = e.Event != nil
		case work.TimelineComment:
			sawComment = e.Comment != nil && e.Comment.Body == "handing off"
		}
	}
	if !sawEvent {
		t.Errorf("timeline missing the status event: %+v", entries)
	}
	if !sawComment {
		t.Errorf("timeline missing the comment: %+v", entries)
	}
	for i := 1; i < len(entries); i++ {
		if entries[i].At.Before(entries[i-1].At) {
			t.Errorf("timeline out of order at %d", i)
		}
	}

	var sink any
	if code := getJSON(t, ts.URL+"/api/work/tickets/BW-99/timeline", &sink); code != http.StatusNotFound {
		t.Errorf("timeline for missing ticket = %d, want 404", code)
	}
}

func TestListTicketsDueEscalationAndTurnFilters(t *testing.T) {
	db := filepath.Join(t.TempDir(), "test.db")
	t.Setenv("BITWING_DB", db)

	ctx := context.Background()
	seed, err := work.Open(ctx, work.DBPath())
	if err != nil {
		t.Fatalf("open seed store: %v", err)
	}
	yesterday := time.Now().UTC().AddDate(0, 0, -1)
	if _, err := seed.CreateTicket(ctx, work.Ticket{Title: "overdue one", DueAt: &yesterday}); err != nil {
		t.Fatalf("seed overdue ticket: %v", err)
	}
	escalatedTk, err := seed.CreateTicket(ctx, work.Ticket{Title: "escalated one"})
	if err != nil {
		t.Fatalf("seed escalated ticket: %v", err)
	}
	if _, err := seed.RaiseEscalation(ctx, escalatedTk.ID, "agent-birch", "which way?", ""); err != nil {
		t.Fatalf("seed escalation: %v", err)
	}
	if _, err := seed.CreateTicket(ctx, work.Ticket{Title: "plain one"}); err != nil {
		t.Fatalf("seed plain ticket: %v", err)
	}
	nextWeek := time.Now().UTC().AddDate(0, 0, 5)
	if _, err := seed.CreateTicket(ctx, work.Ticket{Title: "due soon", DueAt: &nextWeek}); err != nil {
		t.Fatalf("seed due-soon ticket: %v", err)
	}
	if err := seed.Close(); err != nil {
		t.Fatalf("close seed store: %v", err)
	}

	srv, err := NewServer(ctx, config.Config{HTTPAddr: ":0", DatabasePath: db})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewServer(srv.buildRouter())
	t.Cleanup(ts.Close)

	list := func(params string) []work.Ticket {
		t.Helper()
		var page work.TicketPage
		if code := getJSON(t, ts.URL+"/api/work/tickets"+params, &page); code != http.StatusOK {
			t.Fatalf("list %q status = %d", params, code)
		}
		return page.Tickets
	}
	titles := func(tickets []work.Ticket) []string {
		out := make([]string, len(tickets))
		for i, tk := range tickets {
			out[i] = tk.Title
		}
		return out
	}

	if got := list(""); len(got) != 4 {
		t.Errorf("unfiltered = %v, want all 4", titles(got))
	}
	if got := list("?overdue=1"); len(got) != 1 || got[0].Title != "overdue one" {
		t.Errorf("overdue=1 = %v, want exactly [overdue one]", titles(got))
	}
	if got := list("?escalated=1"); len(got) != 1 || got[0].Title != "escalated one" {
		t.Errorf("escalated=1 = %v, want exactly [escalated one]", titles(got))
	}
	// safety: the open escalation is addressed to the owner, so it is the one
	// ticket on the human's turn; the rest sit on the agent's.
	if got := list("?turn=owner"); len(got) != 1 || got[0].Title != "escalated one" {
		t.Errorf("turn=owner = %v, want exactly [escalated one]", titles(got))
	}
	if got := list("?turn=agent"); len(got) != 3 {
		t.Errorf("turn=agent = %v, want the three unescalated tickets", titles(got))
	}
	if got := list("?turn=none"); len(got) != 0 {
		t.Errorf("turn=none = %v, want nothing: no ticket here is blocked or terminal", titles(got))
	}
	got := list("?due_within=7")
	if len(got) != 2 {
		t.Fatalf("due_within=7 = %v, want the overdue and due-soon tickets", titles(got))
	}
	for _, tk := range got {
		if tk.Title != "overdue one" && tk.Title != "due soon" {
			t.Errorf("due_within=7 included %q", tk.Title)
		}
	}

	resp, err := http.Get(ts.URL + "/api/work/tickets?due_within=soon")
	if err != nil {
		t.Fatalf("GET due_within=soon: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("due_within=soon status = %d, want 400", resp.StatusCode)
	}

	// safety: a removed seat name must be refused, not answered with 200 plus
	// [], which reads as "no work is waiting on that party".
	resp, err = http.Get(ts.URL + "/api/work/tickets?turn=builder")
	if err != nil {
		t.Fatalf("GET turn=builder: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("turn=builder status = %d, want 400", resp.StatusCode)
	}
}

func TestPatchTicketStatusAuthorizedBy(t *testing.T) {
	ts := newTestServer(t)

	var updated work.Ticket
	code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/tickets/BW-1",
		map[string]string{"status": "ready", "authorized_by": "ledger-owner (session 7)"}, &updated)
	if code != http.StatusOK {
		t.Fatalf("patch status = %d", code)
	}
	if updated.Status != "ready" {
		t.Errorf("status = %q, want ready", updated.Status)
	}

	// safety: the events HTTP route is gone, so read the ledger through the store.
	ctx := context.Background()
	store, err := work.Open(ctx, work.DBPath())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = store.Close() }()
	id, err := store.ResolveTicketKey(ctx, updated.Key)
	if err != nil {
		t.Fatalf("resolve ticket key: %v", err)
	}
	events, err := store.ListTicketEvents(ctx, id)
	if err != nil {
		t.Fatalf("list ticket events: %v", err)
	}
	var found bool
	for _, e := range events {
		if e.Kind == work.EventStatus && e.To == "ready" {
			found = true
			if e.AuthorizedBy != "ledger-owner (session 7)" {
				t.Errorf("status event authorized_by = %q, want %q", e.AuthorizedBy, "ledger-owner (session 7)")
			}
		}
	}
	if !found {
		t.Errorf("no status event to ready recorded: %+v", events)
	}
}

func TestGroupStatusEndpoint(t *testing.T) {
	ts := newTestServer(t)
	seed, err := work.Open(context.Background(), work.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = seed.Close() }()
	group, err := seed.CreateGroup(context.Background(), work.Group{Title: "group"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.CreateTicketInGroup(context.Background(), work.Ticket{Title: "unfinished"}, group.ID, "test"); err != nil {
		t.Fatal(err)
	}
	for _, status := range work.GroupStatuses {
		var updated work.Group
		if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/groups/"+group.Key, map[string]any{"status": status, "description": status}, &updated); code != http.StatusOK {
			t.Fatalf("status %s returned %d", status, code)
		}
		if updated.Status != status || updated.Description != status {
			t.Fatalf("updated: %+v", updated)
		}
	}
	var roots []work.GroupNode
	if code := getJSON(t, ts.URL+"/api/work/groups", &roots); code != http.StatusOK {
		t.Fatalf("list: %d", code)
	}
	if len(roots) != 1 || roots[0].Status != work.GroupCancelled || len(roots[0].Tickets) != 1 {
		t.Fatalf("list lost cancelled history: %+v", roots)
	}
	if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/groups/"+group.Key, map[string]any{"status": "open"}, nil); code != http.StatusBadRequest {
		t.Fatalf("invalid status: %d", code)
	}
}

func TestCreateGroupEndpoint(t *testing.T) {
	ts := newTestServer(t)

	var created work.Group
	code := sendJSON(t, http.MethodPost, ts.URL+"/api/work/groups", map[string]any{
		"title":       "feature x",
		"description": "what it collects",
		"repo":        "bitwing",
		"labels":      []string{"Perf", "gates"},
	}, &created)
	if code != http.StatusCreated {
		t.Fatalf("create group status = %d, want 201", code)
	}
	if created.Key != "G-1" || created.Title != "feature x" || created.Repo != "bitwing" {
		t.Fatalf("created group = %+v", created)
	}
	if created.Status != work.GroupTriage {
		t.Errorf("created status = %q, want %q", created.Status, work.GroupTriage)
	}
	if !slices.Equal(created.Labels, []string{"gates", "perf"}) {
		t.Errorf("created labels = %v, want the lowercased pair", created.Labels)
	}

	var child work.Group
	if code := sendJSON(t, http.MethodPost, ts.URL+"/api/work/groups", map[string]any{
		"title": "child", "parent": "G-1",
	}, &child); code != http.StatusCreated {
		t.Fatalf("create child status = %d, want 201", code)
	}
	if child.ParentKey != created.Key {
		t.Errorf("child parent = %q, want %q", child.ParentKey, created.Key)
	}
	if child.Repo != "bitwing" {
		t.Errorf("child repo = %q, want the parent's", child.Repo)
	}

	for name, refusal := range map[string]struct {
		payload map[string]any
		want    int
	}{
		"blank title":        {map[string]any{"title": "   "}, http.StatusBadRequest},
		"unparseable parent": {map[string]any{"title": "orphan", "parent": "nope"}, http.StatusBadRequest},
		"unknown field":      {map[string]any{"title": "x", "shape": "round"}, http.StatusBadRequest},
		"a named parent that does not exist is a missing referent, not a bad body": {map[string]any{"title": "orphan", "parent": "G-99"}, http.StatusNotFound},
	} {
		if code := sendJSON(t, http.MethodPost, ts.URL+"/api/work/groups", refusal.payload, nil); code != refusal.want {
			t.Errorf("%s = %d, want %d", name, code, refusal.want)
		}
	}
}
