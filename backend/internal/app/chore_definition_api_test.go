package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestChoreAPIRecordsExecutorNeutralRun(t *testing.T) {
	ts := newChoreServer(t)

	definition := map[string]any{
		"name": "architecture", "prompt": "review recent changes", "executor": "reviewer",
		"cadence": "1d", "policy_refs": []string{"private:sparkwing/security"},
		"contract": map[string]any{
			"version":     1,
			"schedule":    map[string]any{"kind": "interval", "expression": "1d"},
			"scope":       map[string]any{"repositories": []string{"sparkwing", "sample-api"}, "context_refs": []string{"repo:security"}},
			"executor":    map[string]any{"eligible": []string{"reviewer", "script"}, "preferred": "reviewer"},
			"output":      map[string]any{"schema": "bitwing.findings", "version": 1, "required_evidence": []string{"report"}, "destination": "findings"},
			"dedup":       map[string]any{"strategy": "fingerprint", "scope": "repository"},
			"promotion":   map[string]any{"mode": "threshold", "threshold": 3},
			"retry":       map[string]any{"max_attempts": 2, "backoff": "30m"},
			"escalation":  map[string]any{"after_attempts": 2, "audience": "lead"},
			"remediation": map[string]any{"allowed": false},
		},
	}
	var chore work.Chore
	if code := postJSON(t, ts.URL+"/api/work/chore-definitions", definition, &chore); code != http.StatusOK {
		t.Fatalf("upsert chore status = %d", code)
	}
	if len(chore.PolicyRefs) != 1 || !chore.Enabled ||
		chore.Contract.Promotion.Threshold != 3 || chore.Contract.Remediation.Allowed {
		t.Fatalf("chore = %+v", chore)
	}
	var shown work.Chore
	if code := getJSON(t, ts.URL+"/api/work/chore-definitions/architecture", &shown); code != http.StatusOK {
		t.Fatalf("get chore status = %d", code)
	}
	if shown.Name != chore.Name || len(shown.Contract.Scope.Repositories) != 2 {
		t.Fatalf("shown chore = %+v", shown)
	}

	var due []work.Chore
	if code := getJSON(t, ts.URL+"/api/work/chore-definitions?due=1&executor=reviewer", &due); code != http.StatusOK {
		t.Fatalf("due chores status = %d", code)
	}
	if len(due) != 1 || due[0].Name != "architecture" {
		t.Fatalf("due chores = %+v", due)
	}

	var run work.ChoreRun
	if code := postJSON(t, ts.URL+"/api/work/chore-definitions/architecture/claim",
		map[string]string{"holder": "worker-a"}, &run); code != http.StatusOK {
		t.Fatalf("claim chore status = %d", code)
	}
	if run.Status != work.ChoreRunRunning || run.Holder != "worker-a" {
		t.Fatalf("run = %+v", run)
	}
	var conflict map[string]string
	if code := postJSON(t, ts.URL+"/api/work/chore-definitions/architecture/claim",
		map[string]string{"holder": "worker-b"}, &conflict); code != http.StatusConflict {
		t.Fatalf("competing claim status = %d, want 409", code)
	}

	var discovery work.ChoreOutcomeDiscovery
	if code := getJSON(t, ts.URL+"/api/work/chore-runs/1/outcome", &discovery); code != http.StatusOK {
		t.Fatalf("outcome discovery status = %d", code)
	}
	envelope := discovery.Envelope
	envelope.IdempotencyKey = "architecture/run-1/v1"
	envelope.Evidence[0].Value = json.RawMessage(`{"review":"passed"}`)
	var receipt work.ChoreOutcomeReceipt
	if code := postJSON(t, ts.URL+"/api/work/chore-runs/1/deliver", envelope, &receipt); code != http.StatusOK {
		t.Fatalf("deliver chore status = %d", code)
	}
	if receipt.Outcome != work.ChoreRunSucceeded || receipt.Replay {
		t.Fatalf("delivery receipt = %+v", receipt)
	}
	if code := postJSON(t, ts.URL+"/api/work/chore-runs/1/deliver", envelope, &receipt); code != http.StatusOK || !receipt.Replay {
		t.Fatalf("replay status = %d, receipt = %+v", code, receipt)
	}

	var history work.ChoreRunPage
	if code := getJSON(t, ts.URL+"/api/work/chore-runs?chore=architecture", &history); code != http.StatusOK {
		t.Fatalf("chore history status = %d", code)
	}
	if len(history.Runs) != 1 || history.Runs[0].Status != work.ChoreRunSucceeded || history.Runs[0].CompletedAt == nil {
		t.Fatalf("chore runs = %+v", history)
	}
	var removedQuery map[string]string
	if code := getJSON(t, ts.URL+"/api/work/chore-runs?routine=architecture", &removedQuery); code != http.StatusBadRequest {
		t.Fatalf("removed routine query status = %d, want 400", code)
	}
	var outcomes []work.ChoreOutcomeDelivery
	if code := getJSON(t, ts.URL+"/api/work/chore-outcomes", &outcomes); code != http.StatusOK {
		t.Fatalf("chore outcomes status = %d", code)
	}
	if len(outcomes) != 1 || outcomes[0].Receipt.Chore != "architecture" ||
		outcomes[0].Receipt.Outcome != work.ChoreRunSucceeded {
		t.Fatalf("chore outcomes = %+v", outcomes)
	}
	var byChore []work.ChoreOutcomeDelivery
	if code := getJSON(t, ts.URL+"/api/work/chore-outcomes?chore=architecture", &byChore); code != http.StatusOK || len(byChore) != 1 {
		t.Fatalf("outcomes by chore status = %d, deliveries = %+v", code, byChore)
	}
	var otherChore []work.ChoreOutcomeDelivery
	if code := getJSON(t, ts.URL+"/api/work/chore-outcomes?chore=nothing", &otherChore); code != http.StatusOK || len(otherChore) != 0 {
		t.Fatalf("outcomes of an unrelated chore status = %d, deliveries = %+v", code, otherChore)
	}
	var byRun []work.ChoreOutcomeDelivery
	if code := getJSON(t, ts.URL+"/api/work/chore-outcomes?run=1", &byRun); code != http.StatusOK ||
		len(byRun) != 1 || byRun[0].Receipt.RunID != 1 {
		t.Fatalf("outcome by run status = %d, deliveries = %+v", code, byRun)
	}
	var bounded []work.ChoreOutcomeDelivery
	if code := getJSON(t, ts.URL+"/api/work/chore-outcomes?limit=1", &bounded); code != http.StatusOK ||
		len(bounded) != 1 || bounded[0].Receipt.RunID != 1 {
		t.Fatalf("bounded outcomes status = %d, deliveries = %+v", code, bounded)
	}
}

func TestChoreOutcomeReadsRefuseAmbiguousOrAbsentSelections(t *testing.T) {
	ts := newChoreServer(t)

	var body map[string]string
	if code := getJSON(t, ts.URL+"/api/work/chore-outcomes?run=0", &body); code != http.StatusBadRequest {
		t.Fatalf("nonpositive run status = %d, want 400", code)
	}
	if code := getJSON(t, ts.URL+"/api/work/chore-outcomes?run=1&chore=architecture", &body); code != http.StatusBadRequest ||
		!strings.Contains(body["error"], "cannot be combined") {
		t.Fatalf("combined selectors status = %d, error = %+v", code, body)
	}
	if code := getJSON(t, ts.URL+"/api/work/chore-outcomes?run=99", &body); code != http.StatusNotFound {
		t.Fatalf("undelivered run status = %d, want 404", code)
	}
	for _, bad := range []string{"0", "-1", "all"} {
		if code := getJSON(t, ts.URL+"/api/work/chore-outcomes?limit="+bad, &body); code != http.StatusBadRequest ||
			!strings.Contains(body["error"], "limit must be a positive integer") {
			t.Fatalf("limit=%s status = %d, error = %+v", bad, code, body)
		}
	}
	var empty []work.ChoreOutcomeDelivery
	if code := getJSON(t, ts.URL+"/api/work/chore-outcomes", &empty); code != http.StatusOK || len(empty) != 0 {
		t.Fatalf("empty history status = %d, deliveries = %+v", code, empty)
	}
}

func TestChoreAPIRefusesInvalidDelivery(t *testing.T) {
	ts := newChoreServer(t)
	var missing map[string]string
	if code := getJSON(t, ts.URL+"/api/work/chore-definitions/missing", &missing); code != http.StatusNotFound {
		t.Fatalf("missing chore status = %d, want 404", code)
	}
	if code := postJSON(t, ts.URL+"/api/work/chore-runs/nope/deliver", map[string]string{}, &missing); code != http.StatusBadRequest {
		t.Fatalf("invalid deliver run id status = %d, want 400", code)
	}
}

func TestChoreAPIHonorsExplicitDisabledDefinition(t *testing.T) {
	ts := newChoreServer(t)
	var chore work.Chore
	if code := postJSON(t, ts.URL+"/api/work/chore-definitions", map[string]any{
		"name": "paused", "prompt": "review", "executor": "reviewer",
		"cadence": "1d", "enabled": false,
	}, &chore); code != http.StatusOK {
		t.Fatalf("upsert chore status = %d", code)
	}
	if chore.Enabled {
		t.Fatalf("chore = %+v, want disabled", chore)
	}
}

func TestChoreAPIRefusesRemovedTargetField(t *testing.T) {
	ts := newChoreServer(t)
	var body map[string]string
	if code := postJSON(t, ts.URL+"/api/work/chore-definitions", map[string]any{
		"name": "removed-shape", "prompt": "review", "executor": "reviewer",
		"cadence": "1d", "target": "sparkwing",
	}, &body); code != http.StatusBadRequest {
		t.Fatalf("removed target field status = %d, want 400", code)
	}
}
