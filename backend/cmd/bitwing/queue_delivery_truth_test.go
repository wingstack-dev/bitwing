package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestQueueOutputMatchesQueuedMembershipAndOrder(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, ticketCmd(), "create", "-t", "triage only", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "create", "-t", "ready work", "-s", "ready", "-p", "P1", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "create", "-t", "in flight work", "-s", "in_flight", "-p", "P1", "-o", "plain")

	out := mustRunCLI(t, ticketCmd(), "queue", "-o", "pretty")
	if strings.Contains(out, "triaged") || strings.Contains(out, "deferred") || strings.Contains(out, "untriaged") {
		t.Fatalf("queue output contains triage-only rendering:\n%s", out)
	}
	if strings.Contains(out, "BW-1") || !strings.Contains(out, "BW-2") || !strings.Contains(out, "BW-3") {
		t.Fatalf("queue output does not match queued membership:\n%s", out)
	}
	if strings.Index(out, "BW-3") > strings.Index(out, "BW-2") {
		t.Fatalf("in-flight work should drain before ready work at equal priority:\n%s", out)
	}

	jsonOut := mustRunCLI(t, ticketCmd(), "queue", "-o", "json")
	queued := decodeNDJSON[work.Ticket](t, jsonOut)
	if len(queued) != 2 || queued[0].Key != "BW-3" || queued[1].Key != "BW-2" {
		t.Fatalf("queue JSON = %+v, want in-flight then ready", queued)
	}
}

func TestDeliveryDropUsesPersistedReasonForOutputAndComment(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "delivery fixture", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "delivery", "declare", "-i", "BW-1", "-r", "vault", "-o", "plain")

	mustRunCLI(t, ticketCmd(), "delivery", "drop", "-i", "BW-1", "-r", "vault", "-m", "first reason", "-o", "plain")
	repeated := mustRunCLI(t, ticketCmd(), "delivery", "drop", "-i", "BW-1", "-r", "vault", "-m", "second reason", "-o", "json")
	var emitted work.Delivery
	if err := json.Unmarshal([]byte(repeated), &emitted); err != nil {
		t.Fatalf("repeated withdrawal output is not JSON: %v\n%s", err, repeated)
	}
	if emitted.Status != work.DeliveryWithdrawn || emitted.WithdrawnReason != "first reason" {
		t.Fatalf("repeated withdrawal output = %+v, want persisted first reason", emitted)
	}

	listed := decodeNDJSON[work.Delivery](t, mustRunCLI(t, ticketCmd(), "delivery", "list", "-i", "BW-1", "-o", "json"))
	if len(listed) != 1 || listed[0].WithdrawnReason != "first reason" {
		t.Fatalf("persisted deliveries = %+v, want first reason", listed)
	}
	comments, err := openTestDBStore(t).ListComments(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 2 || comments[1].Body != "withdrew the delivery to vault: first reason" {
		t.Fatalf("withdrawal comments = %+v, want repeated comment to use persisted reason", comments)
	}
}
