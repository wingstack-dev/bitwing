package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/config"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// newInboxServer's escalation is the sole awaiting item.
func newInboxServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	db := filepath.Join(t.TempDir(), "test.db")
	t.Setenv("BITWING_DB", db)

	ctx := context.Background()
	seed, err := work.Open(ctx, work.DBPath())
	if err != nil {
		t.Fatalf("open seed store: %v", err)
	}
	tk, err := seed.CreateTicket(ctx, work.Ticket{Title: "ship behind a flag?"})
	if err != nil {
		t.Fatalf("seed ticket: %v", err)
	}
	if _, err := seed.RaiseEscalation(ctx, tk.ID, "agent-birch", "flag or block on legal?", ""); err != nil {
		t.Fatalf("seed escalation: %v", err)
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
	return ts, tk.Key
}

func TestNeedsHumanInboxAPI(t *testing.T) {
	ts, _ := newInboxServer(t)

	var inbox work.NeedsHuman
	if code := getJSON(t, ts.URL+"/api/work/inbox", &inbox); code != http.StatusOK {
		t.Fatalf("inbox status = %d", code)
	}
	var decisions int
	for _, it := range inbox.Items {
		if it.Kind == work.AwaitDecision {
			decisions++
		}
	}
	if decisions != 1 {
		t.Errorf("decision items = %d, want 1", decisions)
	}
	if len(inbox.Items) != 1 {
		t.Errorf("items = %d, want 1 (the escalation only)", len(inbox.Items))
	}
}

func TestResolveEscalationAPIClearsTheInbox(t *testing.T) {
	ts, key := newInboxServer(t)

	var esc work.Escalation
	if code := postJSON(t, ts.URL+"/api/work/tickets/"+key+"/escalation/resolve",
		map[string]string{"answer": "ship behind a flag"}, &esc); code != http.StatusOK {
		t.Fatalf("resolve status = %d", code)
	}
	if esc.Status != work.EscalationResolved || esc.Resolution != "ship behind a flag" {
		t.Errorf("resolved escalation = %+v", esc)
	}

	var inbox work.NeedsHuman
	if code := getJSON(t, ts.URL+"/api/work/inbox", &inbox); code != http.StatusOK {
		t.Fatalf("inbox status = %d", code)
	}
	for _, it := range inbox.Items {
		if it.Kind == work.AwaitDecision {
			t.Errorf("decision item still present after resolve: %+v", it)
		}
	}
}

// newAckInboxServer's board gives the inbox one gating decision plus a single
// hideable ack.
func newAckInboxServer(t *testing.T) *httptest.Server {
	t.Helper()
	db := filepath.Join(t.TempDir(), "test.db")
	t.Setenv("BITWING_DB", db)

	ctx := context.Background()
	seed, err := work.Open(ctx, work.DBPath())
	if err != nil {
		t.Fatalf("open seed store: %v", err)
	}
	decision, err := seed.CreateTicket(ctx, work.Ticket{Title: "ship behind a flag?"})
	if err != nil {
		t.Fatalf("seed decision: %v", err)
	}
	if _, err := seed.RaiseEscalation(ctx, decision.ID, "agent-birch", "flag or block?", ""); err != nil {
		t.Fatalf("seed escalation: %v", err)
	}
	ack, err := seed.CreateTicket(ctx, work.Ticket{Title: "finished work"})
	if err != nil {
		t.Fatalf("seed ack ticket: %v", err)
	}
	done := work.StatusDone
	if _, err := seed.UpdateTicket(ctx, ack.ID, work.TicketUpdate{Status: &done}, "agent-maple"); err != nil {
		t.Fatalf("set done: %v", err)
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
	return ts
}

func TestNeedsHumanInboxAPIHidesAcksByDefault(t *testing.T) {
	ts := newAckInboxServer(t)

	var inbox work.NeedsHuman
	if code := getJSON(t, ts.URL+"/api/work/inbox", &inbox); code != http.StatusOK {
		t.Fatalf("inbox status = %d", code)
	}
	for _, it := range inbox.Items {
		if it.Kind == work.AwaitAck {
			t.Errorf("ack leaked into the default API view: %+v", it)
		}
	}
	if inbox.HiddenAcks != 1 {
		t.Errorf("hidden_acks = %d, want 1", inbox.HiddenAcks)
	}
}

func TestNeedsHumanInboxAPIAllIncludesAcks(t *testing.T) {
	ts := newAckInboxServer(t)

	var inbox work.NeedsHuman
	if code := getJSON(t, ts.URL+"/api/work/inbox?all=true", &inbox); code != http.StatusOK {
		t.Fatalf("inbox status = %d", code)
	}
	acks := 0
	for _, it := range inbox.Items {
		if it.Kind == work.AwaitAck {
			acks++
		}
	}
	if acks != 1 {
		t.Errorf("ack rows under ?all=true = %d, want 1", acks)
	}
	if inbox.HiddenAcks != 0 {
		t.Errorf("hidden_acks = %d, want 0 under ?all=true", inbox.HiddenAcks)
	}
}

func TestResolveEscalationAPIRejectsEmptyAnswer(t *testing.T) {
	ts, key := newInboxServer(t)

	var out map[string]string
	if code := postJSON(t, ts.URL+"/api/work/tickets/"+key+"/escalation/resolve",
		map[string]string{"answer": ""}, &out); code != http.StatusBadRequest {
		t.Errorf("empty-answer status = %d, want 400", code)
	}
}
