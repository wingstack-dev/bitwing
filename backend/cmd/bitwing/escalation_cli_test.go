package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestEscalationCLIFlow(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "Needs a call", "-o", "plain")

	out := mustRunCLI(t, escalationCmd(), "raise", "-i", "BW-1", "-m", "flag or block?", "-o", "json")
	var esc work.Escalation
	if err := json.Unmarshal([]byte(out), &esc); err != nil {
		t.Fatalf("raise output not JSON: %v\n%s", err, out)
	}
	if esc.Status != work.EscalationOpen || esc.Question != "flag or block?" {
		t.Fatalf("unexpected escalation: %+v", esc)
	}

	if _, err := runCLI(t, escalationCmd(), "raise", "-i", "BW-1", "-m", "another"); err == nil {
		t.Error("expected second raise to fail")
	}

	out = mustRunCLI(t, ticketCmd(), "list", "--escalated", "-o", "plain")
	if strings.TrimSpace(out) != "BW-1" {
		t.Fatalf("escalated filter = %q, want BW-1", strings.TrimSpace(out))
	}

	mustRunCLI(t, escalationCmd(), "resolve", "-i", "BW-1", "-m", "ship behind a flag", "-o", "plain")

	out = mustRunCLI(t, ticketCmd(), "list", "--escalated", "-o", "plain")
	if strings.TrimSpace(out) != "" {
		t.Fatalf("escalated filter after resolve = %q, want empty", strings.TrimSpace(out))
	}

	out = mustRunCLI(t, ticketCmd(), "show", "-i", "BW-1", "-o", "json")
	var shown ticketWithComments
	if err := json.Unmarshal([]byte(out), &shown); err != nil {
		t.Fatalf("show output not JSON: %v\n%s", err, out)
	}
	if shown.Escalation != nil {
		t.Errorf("expected no open escalation after resolve, got %+v", shown.Escalation)
	}
	if len(shown.Comments) != 1 || !strings.Contains(shown.Comments[0].Body, "ship behind a flag") {
		t.Fatalf("expected resolution comment, got %+v", shown.Comments)
	}
}

func TestEscalationListOpenBoardWide(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "One", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "create", "-t", "Two", "-o", "plain")
	mustRunCLI(t, escalationCmd(), "raise", "-i", "BW-1", "-m", "q1", "-o", "plain")
	mustRunCLI(t, escalationCmd(), "raise", "-i", "BW-2", "-m", "q2", "-o", "plain")

	out := mustRunCLI(t, escalationCmd(), "list", "-o", "json")
	open := decodeNDJSON[work.Escalation](t, out)
	if len(open) != 2 {
		t.Fatalf("open escalations = %d, want 2", len(open))
	}
}

func TestEscalationRaiseRequiresMessage(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "Work", "-o", "plain")
	if _, err := runCLI(t, escalationCmd(), "raise", "-i", "BW-1"); err == nil {
		t.Error("expected raise without -m to fail")
	}
}
