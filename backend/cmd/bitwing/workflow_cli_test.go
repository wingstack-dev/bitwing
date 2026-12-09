package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestWorkflowCLI_PublishCreateDiscoverEvidenceAndTransition(t *testing.T) {
	useTempWorkDB(t)
	definition := work.WorkflowDefinition{
		Key: "cli-flow", InitialState: "open",
		States: []work.WorkflowState{
			{Name: "open", Label: "Open", Order: 10, Queue: "next", Turn: work.TurnAgent},
			{Name: "closed", Label: "Closed", Order: 20, Terminal: true},
		},
		Transitions: []work.WorkflowTransition{{
			Name: "close", From: []string{"open"}, To: "closed",
			Requirements: []work.WorkflowEvidenceRequirement{{Kind: "checks", RevisionBound: true}},
		}},
	}
	raw, err := json.Marshal(definition)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "workflow.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	published := mustRunCLI(t, ticketWorkflowCmd(), "publish", "--file", path)
	var def work.WorkflowDefinition
	if err := json.Unmarshal([]byte(published), &def); err != nil {
		t.Fatalf("publish output: %v\n%s", err, published)
	}
	if def.Version != 1 {
		t.Fatalf("published version = %d, want 1", def.Version)
	}

	created := mustRunCLI(t, ticketCmd(), "create", "-t", "custom", "--workflow", def.Key, "-o", "json")
	var ticket work.Ticket
	if err := json.Unmarshal([]byte(created), &ticket); err != nil {
		t.Fatal(err)
	}
	if ticket.WorkflowState != "open" || ticket.WorkflowVersion != def.Version {
		t.Fatalf("created ticket = %+v", ticket)
	}

	discovered := mustRunCLI(t, ticketCmd(), "transitions", "-i", ticket.Key, "--revision", "abc", "-o", "json")
	transitions := decodeNDJSON[work.TicketTransition](t, discovered)
	if len(transitions) != 1 || len(transitions[0].MissingEvidence) != 1 {
		t.Fatalf("transitions = %+v", transitions)
	}

	mustRunCLI(t, ticketCmd(), "evidence", "-i", ticket.Key, "--kind", "checks", "--revision", "abc", "-o", "json")
	closed := mustRunCLI(t, ticketCmd(), "transition", "-i", ticket.Key, "--name", "close", "--revision", "abc", "--idempotency-key", "close-abc", "-o", "json")
	var result work.WorkflowTransitionResult
	if err := json.Unmarshal([]byte(closed), &result); err != nil {
		t.Fatal(err)
	}
	if result.Ticket.WorkflowState != "closed" || !result.Ticket.Terminal() {
		t.Fatalf("closed ticket = %+v", result.Ticket)
	}
	receipts := mustRunCLI(t, ticketCmd(), "transition-occurrences", "-i", ticket.Key, "-o", "json")
	occurrences := decodeNDJSON[work.WorkflowTransitionOccurrence](t, receipts)
	if len(occurrences) != 1 || occurrences[0].IdempotencyKey != "close-abc" {
		t.Fatalf("transition occurrences = %+v", occurrences)
	}
	plain := mustRunCLI(t, ticketCmd(), "transition-occurrences", "-i", ticket.Key, "-o", "plain")
	if strings.TrimSpace(plain) != strconv.FormatInt(occurrences[0].ID, 10) {
		t.Fatalf("plain transition occurrence = %q", plain)
	}
	if _, err := runCLI(t, ticketCmd(), "transition", "-i", ticket.Key, "--name", "close"); err == nil || !strings.Contains(err.Error(), "--idempotency-key") {
		t.Fatalf("missing idempotency identity error = %v", err)
	}
	defaultJSON := mustRunCLI(t, ticketCmd(), "create", "-t", "default", "-o", "json")
	var defaultTicket work.Ticket
	if err := json.Unmarshal([]byte(defaultJSON), &defaultTicket); err != nil {
		t.Fatal(err)
	}
	if _, err := runCLI(t, ticketCmd(), "transition", "-i", defaultTicket.Key, "--name", "resume", "--idempotency-key", "resume-1", "-o", "json"); err == nil || !strings.Contains(err.Error(), "built-in ticket@1 lifecycle") {
		t.Fatalf("built-in generic transition error = %v", err)
	}
}

func TestWorkflowPublishRejectsRoleField(t *testing.T) {
	useTempWorkDB(t)
	path := filepath.Join(t.TempDir(), "workflow.json")
	raw := `{"key":"old-role","initial_state":"open","states":[{"name":"open","label":"Open","order":1,"role":"builder"}]}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runCLI(t, ticketWorkflowCmd(), "publish", "--file", path); err == nil || !strings.Contains(err.Error(), `unknown field "role"`) {
		t.Fatalf("role field error = %v", err)
	}
}

func TestWorkflowCLI_DefaultListUsesPinnedTerminalMetadata(t *testing.T) {
	useTempWorkDB(t)
	s := openTestDBStore(t)
	def, err := s.PutWorkflow(t.Context(), work.WorkflowDefinition{
		Key: "cli-name-collisions", InitialState: work.StatusDone,
		States: []work.WorkflowState{
			{Name: work.StatusDone, Label: "Needs packaging", Order: 10, Queue: "next", Turn: work.TurnAgent},
			{Name: work.StatusCancelled, Label: "Needs retry", Order: 20, Queue: "next", Turn: work.TurnAgent},
			{Name: "released", Label: "Released", Order: 30, Terminal: true},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	mustRunCLI(t, ticketCmd(), "create", "-t", "active done", "--workflow", def.Key, "-o", "plain")
	mustRunCLI(t, ticketCmd(), "create", "-t", "active cancelled", "--workflow", def.Key, "--workflow-state", work.StatusCancelled, "-o", "plain")
	mustRunCLI(t, ticketCmd(), "create", "-t", "terminal released", "--workflow", def.Key, "--workflow-state", "released", "-o", "plain")

	out := mustRunCLI(t, ticketCmd(), "list", "-o", "json")
	tickets := decodeNDJSON[work.Ticket](t, out)
	seen := map[string]bool{}
	for _, ticket := range tickets {
		seen[ticket.Title] = true
	}
	if !seen["active done"] || !seen["active cancelled"] || seen["terminal released"] {
		t.Fatalf("default CLI list = %+v", tickets)
	}
}

func TestWorkflowPublishAndShowAcceptOutputFlag(t *testing.T) {
	useTempWorkDB(t)
	definition := work.WorkflowDefinition{
		Key: "output-flow", InitialState: "open",
		States:      []work.WorkflowState{{Name: "open", Label: "Open", Order: 10, Terminal: true}},
		Transitions: []work.WorkflowTransition{},
	}
	raw, err := json.Marshal(definition)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "workflow.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	if out := mustRunCLI(t, ticketWorkflowCmd(), "publish", "--file", path, "-o", "plain"); strings.TrimSpace(out) != "output-flow@1" {
		t.Errorf("publish plain output = %q, want output-flow@1", out)
	}
	if out := mustRunCLI(t, ticketWorkflowCmd(), "show", "--key", "output-flow", "-o", "plain"); strings.TrimSpace(out) != "output-flow@1" {
		t.Errorf("show plain output = %q, want output-flow@1", out)
	}

	var def work.WorkflowDefinition
	shown := mustRunCLI(t, ticketWorkflowCmd(), "show", "--key", "output-flow", "-o", "json")
	if err := json.Unmarshal([]byte(shown), &def); err != nil {
		t.Fatalf("show output is not JSON: %v\n%s", err, shown)
	}
	if def.Key != "output-flow" || def.Version != 1 {
		t.Errorf("shown = %s@%d, want output-flow@1", def.Key, def.Version)
	}
}
