package app

import (
	"net/http"
	"testing"
)

// A 200 with an empty list reads as "no messages" and the caller polls forever;
// the 404 says the door is gone.
func TestRemovedMailboxRoutesAreGone(t *testing.T) {
	ts := newTestServer(t)

	var sink any
	if code := getJSON(t, ts.URL+"/api/work/messages", &sink); code != http.StatusNotFound {
		t.Errorf("GET /api/work/messages = %d, want 404 (the mailbox left the ledger)", code)
	}
	if code := sendJSON(t, http.MethodPost, ts.URL+"/api/work/messages",
		map[string]string{"to": "seed-agent", "body": "x"}, nil); code != http.StatusNotFound {
		t.Errorf("POST /api/work/messages = %d, want 404 (the mailbox left the ledger)", code)
	}
}

// The comment assertion proves the scan below ran against a real timeline
// rather than an empty one.
func TestTicketTimelineCarriesCommentsAndNoMessages(t *testing.T) {
	ts := newTestServer(t)

	if code := sendJSON(t, http.MethodPost, ts.URL+"/api/work/tickets/BW-1/comments",
		map[string]string{"author": "agent-birch", "body": "first pass up for review"}, nil); code != http.StatusCreated {
		t.Fatalf("seed comment = %d, want 201", code)
	}

	var entries []struct {
		Kind    string         `json:"kind"`
		Message map[string]any `json:"message"`
	}
	if code := getJSON(t, ts.URL+"/api/work/tickets/BW-1/timeline", &entries); code != http.StatusOK {
		t.Fatalf("timeline status = %d", code)
	}

	kinds := map[string]int{}
	for _, e := range entries {
		kinds[e.Kind]++
		if e.Message != nil {
			t.Errorf("timeline entry of kind %q carries a message payload", e.Kind)
		}
	}
	if kinds["comment"] == 0 {
		t.Fatalf("timeline carries no comment entry (kinds: %v); the scan below would pass on an empty stream", kinds)
	}
	if n := kinds["message"]; n != 0 {
		t.Errorf("timeline served %d message entries; the ledger no longer records agent-to-agent traffic", n)
	}
}
