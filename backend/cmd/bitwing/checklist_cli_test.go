package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/docs"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func publishCLIChecklist(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "checklist.json")
	raw := `{"name":"release-check","title":"Release check","steps":[{"key":"check","title":"Check","instructions":"Run checks","required":true},{"key":"publish","title":"Publish","instructions":"Publish the authorized artifact","required":true}]}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	mustRunCLI(t, workflowCmd(), "publish", "--file", path, "--expected-version", "0", "-o", "json")
	return path
}

func TestChecklistCLIWalksRequiredEvidenceWithoutCreatingTickets(t *testing.T) {
	useTempWorkDB(t)
	publishCLIChecklist(t)
	out := mustRunCLI(t, workflowCmd(), "start", "--name", "release-check", "--title", "First release", "--context", "source abc", "--idempotency-key", "first", "-o", "json")
	if assertNDJSON(t, "start", out) != 1 {
		t.Fatal(out)
	}
	var run work.ChecklistRun
	if err := json.Unmarshal([]byte(out), &run); err != nil {
		t.Fatal(err)
	}
	if run.Key != "WR-1" || len(run.Steps) != 2 {
		t.Fatalf("bad run: %+v", run)
	}
	if _, err := runCLI(t, workflowCmd(), "finish", "--run", run.Key); err == nil {
		t.Fatal("finished without evidence")
	}
	if _, err := runCLI(t, workflowCmd(), "step", "--run", run.Key, "--step", "publish", "--status", "done", "--evidence", "published"); err == nil {
		t.Fatal("completed later required step first")
	}
	evidencePath := filepath.Join(t.TempDir(), "evidence.md")
	if err := os.WriteFile(evidencePath, []byte("Checks passed\nArtifact: abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustRunCLI(t, workflowCmd(), "step", "--run", run.Key, "--step", "check", "--status", "done", "--evidence-file", evidencePath, "--expected-revision", "0")
	next := mustRunCLI(t, workflowCmd(), "next", "--run", run.Key, "-o", "plain")
	if strings.TrimSpace(next) != "publish" {
		t.Fatal(next)
	}
	mustRunCLI(t, workflowCmd(), "step", "--run", run.Key, "--step", "publish", "--status", "blocked", "--note", "Waiting for authorization")
	blocked := mustRunCLI(t, workflowCmd(), "next", "--run", run.Key, "-o", "pretty")
	if !strings.Contains(blocked, "Waiting for authorization") {
		t.Fatal(blocked)
	}
	mustRunCLI(t, workflowCmd(), "step", "--run", run.Key, "--step", "publish", "--status", "done", "--evidence", "Published authorized artifact abc")
	finished := mustRunCLI(t, workflowCmd(), "finish", "--run", run.Key, "-o", "json")
	if err := json.Unmarshal([]byte(finished), &run); err != nil {
		t.Fatal(err)
	}
	if run.Status != "done" || len(run.Events) != 5 {
		t.Fatalf("run %+v", run)
	}
	if out := mustRunCLI(t, ticketCmd(), "list", "-o", "json"); strings.TrimSpace(out) != "" {
		t.Fatalf("checklist created ticket: %s", out)
	}
	if out := mustRunCLI(t, groupCmd(), "tree", "--all", "-o", "json"); strings.TrimSpace(out) != "" {
		t.Fatalf("checklist created group: %s", out)
	}
}

func TestChecklistCLIRejectsOutputBeforeMutating(t *testing.T) {
	useTempWorkDB(t)
	publishCLIChecklist(t)
	if _, err := runCLI(t, workflowCmd(), "start", "--name", "release-check", "-o", "bad"); err == nil {
		t.Fatal("accepted invalid output")
	}
	if out := mustRunCLI(t, workflowCmd(), "runs", "-o", "json"); strings.TrimSpace(out) != "" {
		t.Fatalf("invalid output created run: %s", out)
	}
	mustRunCLI(t, workflowCmd(), "start", "--name", "release-check", "-o", "plain")
	if _, err := runCLI(t, workflowCmd(), "step", "--run", "WR-1", "--step", "check", "--status", "done", "--evidence", "proof", "-o", "bad"); err == nil {
		t.Fatal("accepted invalid output")
	}
	if next := mustRunCLI(t, workflowCmd(), "next", "--run", "WR-1", "-o", "plain"); strings.TrimSpace(next) != "check" {
		t.Fatal(next)
	}
}

func TestChecklistCLIListsAreCompactAndTicketWorkflowsRemainReachable(t *testing.T) {
	useTempWorkDB(t)
	publishCLIChecklist(t)
	out := mustRunCLI(t, workflowCmd(), "list", "-q", "release", "-o", "json")
	if assertNDJSON(t, "list", out) != 1 || strings.Contains(out, "instructions") {
		t.Fatal(out)
	}
	if out := mustRunCLI(t, workflowCmd(), "list", "-q", "missing", "-o", "json"); out != "" {
		t.Fatal(out)
	}
	out = mustRunCLI(t, ticketCmd(), "workflow", "show", "--key", "ticket", "-o", "json")
	var definition work.WorkflowDefinition
	if err := json.Unmarshal([]byte(out), &definition); err != nil {
		t.Fatal(err)
	}
	if definition.Key != "ticket" || len(definition.States) == 0 || len(definition.Transitions) == 0 {
		t.Fatal(out)
	}
	if _, err := runCLI(t, workflowCmd(), "show", "--key", "ticket"); err == nil {
		t.Fatal("old top-level ticket workflow surface survived")
	}
	if out := mustRunCLI(t, workflowCmd(), "list", "--page", strconv.Itoa(math.MaxInt), "-o", "json"); out != "" {
		t.Fatal(out)
	}
	scaffold := mustRunCLI(t, workflowCmd(), "publish", "--scaffold", "-o", "json")
	if assertNDJSON(t, "scaffold", scaffold) != 1 {
		t.Fatal(scaffold)
	}
}

func TestChecklistDocumentationMatchesLifecycleAndCommandSeparation(t *testing.T) {
	page, ok := docs.Find("workflows")
	if !ok {
		t.Fatal("missing workflows page")
	}
	for _, want := range []string{"workflow start", "workflow next", "workflow step", "workflow finish", "ticket workflow publish", "required", "evidence", "version"} {
		if !strings.Contains(page.Body, want) {
			t.Errorf("workflow docs omit %q", want)
		}
	}
}
