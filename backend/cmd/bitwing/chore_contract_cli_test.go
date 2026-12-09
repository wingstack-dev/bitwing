package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestChoreAddClaimCompleteAndHistory(t *testing.T) {
	useTempWorkDB(t)
	t.Setenv("BITWING_HOLDER", "executor-1")

	mustRunCLI(t, choreCmd(), "add",
		"--name", "architecture", "--executor", "reviewer", "--every", "1d",
		"--message", "review recent changes", "--repo", "sparkwing",
		"--policy", "repo:AGENTS.md", "--policy", "private:sparkwing/security", "-o", "plain")
	out := mustRunCLI(t, choreCmd(), "show", "--name", "architecture", "-o", "json")
	var shown work.Chore
	if err := json.Unmarshal([]byte(out), &shown); err != nil {
		t.Fatalf("show output: %v", err)
	}
	if shown.Name != "architecture" || len(shown.Contract.Scope.Repositories) != 1 || shown.Contract.Scope.Repositories[0] != "sparkwing" {
		t.Fatalf("shown chore = %+v", shown)
	}

	out = mustRunCLI(t, choreCmd(), "due", "--executor", "reviewer", "-o", "json")
	due := decodeNDJSON[struct {
		Name         string
		Repositories []string
	}](t, out)
	if len(due) != 1 || due[0].Name != "architecture" || len(due[0].Repositories) != 1 || len(shown.PolicyRefs) != 2 {
		t.Fatalf("due chores = %+v", due)
	}

	out = mustRunCLI(t, choreCmd(), "claim", "--name", "architecture", "-o", "json")
	var run work.ChoreRun
	if err := json.Unmarshal([]byte(out), &run); err != nil {
		t.Fatalf("claim output: %v", err)
	}
	if run.Holder != "executor-1" || run.Status != work.ChoreRunRunning {
		t.Fatalf("claimed run = %+v", run)
	}
	if out := mustRunCLI(t, choreCmd(), "due", "-o", "json"); strings.TrimSpace(out) != "" {
		t.Fatalf("active chore remained due: %s", out)
	}

	out = mustRunCLI(t, choreCmd(), "outcome", "--run", "1", "-o", "json")
	var discovery work.ChoreOutcomeDiscovery
	if err := json.Unmarshal([]byte(out), &discovery); err != nil {
		t.Fatalf("outcome output: %v", err)
	}
	envelope := discovery.Envelope
	envelope.IdempotencyKey = "architecture/run-1/v1"
	raw, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "outcome.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	out = mustRunCLI(t, choreCmd(), "deliver", "--file", path, "-o", "json")
	var receipt work.ChoreOutcomeReceipt
	if err := json.Unmarshal([]byte(out), &receipt); err != nil || receipt.Outcome != work.ChoreRunSucceeded {
		t.Fatalf("deliver output = %+v, %v", receipt, err)
	}

	out = mustRunCLI(t, choreCmd(), "runs", "--name", "architecture", "-o", "json")
	runs := decodeNDJSON[work.ChoreRun](t, out)
	if len(runs) != 2 || runs[0].ID != run.ID {
		t.Fatalf("run history = %+v", runs)
	}
	records := decodeNDJSON[map[string]any](t, out)
	if records[1]["kind"] != "summary" || records[1]["total"] != float64(1) {
		t.Fatalf("page metadata=%v", records[1])
	}
	if _, ok := records[0]["prompt"]; ok {
		t.Fatal("history included prompt")
	}
	if _, ok := records[0]["contract"]; ok {
		t.Fatal("history included full contract")
	}
}

func TestChoreHistoryRejectsInvalidPageBounds(t *testing.T) {
	useTempWorkDB(t)
	for _, args := range [][]string{{"--limit", "0"}, {"--limit", "201"}, {"--page", "0"}, {"--page", "-1"}, {"--snapshot", "-1"}} {
		if _, err := runCLI(t, choreCmd(), append([]string{"runs", "-o", "json"}, args...)...); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestChoreShowRefusesMissingDefinition(t *testing.T) {
	useTempWorkDB(t)
	if _, err := runCLI(t, choreCmd(), "show", "--name", "missing", "-o", "plain"); err == nil {
		t.Fatal("show accepted a missing chore")
	}
}

func TestChoreEventHumanOutputNamesTrigger(t *testing.T) {
	useTempWorkDB(t)
	add := mustRunCLI(t, choreCmd(), "add",
		"--name", "sentry", "--executor", "codex", "--event", "sentry.issue",
		"--message", "inspect the issue", "-o", "pretty")
	show := mustRunCLI(t, choreCmd(), "show", "--name", "sentry", "-o", "pretty")
	list := mustRunCLI(t, choreCmd(), "list", "-o", "pretty")
	for name, output := range map[string]string{"add": add, "show": show, "list": list} {
		if !strings.Contains(output, "on sentry.issue") || strings.Contains(output, "every  ") {
			t.Errorf("%s output = %q", name, output)
		}
	}
}

func TestChoreIsCanonicalContractCLI(t *testing.T) {
	useTempWorkDB(t)
	t.Setenv("BITWING_HOLDER", "event-1")

	out := mustRunCLI(t, choreCmd(), "add",
		"--name", "sentry", "--executor", "codex", "--eligible-executor", "claude,codex",
		"--event", "sentry.issue", "--message", "inspect the issue", "--repo", "sparkwing,sample-api",
		"--context", "repo:security", "--output-schema", "bitwing.findings", "--output-version", "2",
		"--evidence", "report,receipt", "--result", "findings", "--dedup", "fingerprint",
		"--dedup-scope", "repository", "--promotion", "threshold", "--promote-after", "3",
		"--retry-attempts", "2", "--retry-backoff", "30m", "--escalate-after", "2",
		"--escalate-to", "lead", "--allow-remediation", "-o", "json")
	var chore work.Chore
	if err := json.Unmarshal([]byte(out), &chore); err != nil {
		t.Fatal(err)
	}
	if chore.Contract.Schedule.Kind != work.ChoreScheduleEvent || chore.Contract.Output.Version != 2 ||
		chore.Contract.Promotion.Threshold != 3 || !chore.Contract.Remediation.Allowed ||
		len(chore.Contract.Scope.Repositories) != 2 {
		t.Fatalf("chore contract = %+v", chore.Contract)
	}

	out = mustRunCLI(t, choreCmd(), "show", "--name", "sentry", "-o", "json")
	var shown work.Chore
	if err := json.Unmarshal([]byte(out), &shown); err != nil {
		t.Fatal(err)
	}
	if shown.Contract.Output.Version != chore.Contract.Output.Version {
		t.Fatalf("shown chore = %+v", shown)
	}
	out = mustRunCLI(t, choreCmd(), "claim", "--name", "sentry", "-o", "json")
	var run work.ChoreRun
	if err := json.Unmarshal([]byte(out), &run); err != nil {
		t.Fatal(err)
	}
	if run.Contract.Schedule.Expression != "sentry.issue" || run.Contract.Output.Version != 2 {
		t.Fatalf("run snapshot = %+v", run.Contract)
	}
}

func TestChoreOutcomeDiscoveryDeliveryReplayAndHistory(t *testing.T) {
	useTempWorkDB(t)
	t.Setenv("BITWING_HOLDER", "executor-1")
	mustRunCLI(t, choreCmd(), "add",
		"--name", "architecture", "--executor", "codex", "--event", "git.push",
		"--message", "review the change", "--output-schema", "bitwing.report",
		"--output-version", "3", "--evidence", "receipt", "--result", "report", "-o", "json")
	mustRunCLI(t, choreCmd(), "claim", "--name", "architecture", "-o", "json")

	out := mustRunCLI(t, choreCmd(), "outcome", "--run", "1", "-o", "json")
	var discovery work.ChoreOutcomeDiscovery
	if err := json.Unmarshal([]byte(out), &discovery); err != nil {
		t.Fatal(err)
	}
	envelope := discovery.Envelope
	envelope.IdempotencyKey = "architecture/run-1/v1"
	envelope.Report = "No architectural drift found."
	envelope.Evidence[0].Value = json.RawMessage(`{"command":"review","status":"passed"}`)
	raw, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "outcome.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	out = mustRunCLI(t, choreCmd(), "deliver", "--file", path, "-o", "json")
	var receipt work.ChoreOutcomeReceipt
	if err := json.Unmarshal([]byte(out), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.RunID != 1 || receipt.Outcome != work.ChoreRunSucceeded || receipt.Replay {
		t.Fatalf("delivery receipt = %+v", receipt)
	}

	out = mustRunCLI(t, choreCmd(), "deliver", "--file", path, "-o", "json")
	if err := json.Unmarshal([]byte(out), &receipt); err != nil {
		t.Fatal(err)
	}
	if !receipt.Replay {
		t.Fatalf("replay receipt = %+v", receipt)
	}

	index := mustRunCLI(t, choreCmd(), "outcomes", "-o", "json")
	if strings.Contains(index, `"envelope"`) || strings.Contains(index, `"report":`) || !strings.Contains(index, `"run_id":1`) {
		t.Fatal(index)
	}
	out = mustRunCLI(t, choreCmd(), "outcomes", "--run", "1", "-o", "json")
	history := decodeNDJSON[work.ChoreOutcomeDelivery](t, out)
	if len(history) != 1 || history[0].Receipt.Replay || history[0].Envelope.Report != envelope.Report ||
		history[0].Envelope.Evidence[0].Kind != "receipt" {
		t.Fatalf("outcome history = %+v", history)
	}
	if _, err := decodeChoreOutcome(append(raw[:len(raw)-1], []byte(`,"unknown":true}`)...)); err == nil {
		t.Fatal("strict outcome decoder accepted an unknown field")
	}
}

// A run that could not run explains itself in the history a human reads, not
// only in the JSON twin: the reason is the whole record of why nothing ran.
func TestChoreOutcomeHistoryShowsWhyARunDidNotSucceed(t *testing.T) {
	useTempWorkDB(t)
	t.Setenv("BITWING_HOLDER", "executor-1")
	mustRunCLI(t, choreCmd(), "add",
		"--name", "security-review", "--executor", "codex", "--event", "git.push",
		"--message", "review the change", "--result", "report", "-o", "json")
	mustRunCLI(t, choreCmd(), "claim", "--name", "security-review", "-o", "json")

	out := mustRunCLI(t, choreCmd(), "outcome", "--run", "1", "-o", "json")
	var discovery work.ChoreOutcomeDiscovery
	if err := json.Unmarshal([]byte(out), &discovery); err != nil {
		t.Fatal(err)
	}
	envelope := discovery.Envelope
	envelope.IdempotencyKey = "security-review/run-1/v1"
	envelope.Outcome = work.ChoreRunCouldNotRun
	envelope.Attempt = discovery.Envelope.Attempt
	envelope.Reason = "executor unavailable: code=executor_unavailable"
	envelope.Report = ""
	raw, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "outcome.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	mustRunCLI(t, choreCmd(), "deliver", "--file", path, "-o", "json")

	pretty := mustRunCLI(t, choreCmd(), "outcomes", "--run", "1", "-o", "pretty")
	if !strings.Contains(pretty, work.ChoreRunCouldNotRun) {
		t.Errorf("history hides the outcome: %q", pretty)
	}
	if !strings.Contains(pretty, "executor_unavailable") {
		t.Errorf("history hides why the run did not succeed: %q", pretty)
	}
}

func TestChoreDeliverCLIRejectsBlankAndDuplicateFindingFingerprints(t *testing.T) {
	useTempWorkDB(t)
	t.Setenv("BITWING_HOLDER", "executor-1")
	mustRunCLI(t, choreCmd(), "add",
		"--name", "findings", "--executor", "codex", "--event", "git.push",
		"--message", "review the change", "--result", "findings", "-o", "json")
	mustRunCLI(t, choreCmd(), "claim", "--name", "findings", "-o", "json")

	out := mustRunCLI(t, choreCmd(), "outcome", "--run", "1", "-o", "json")
	var discovery work.ChoreOutcomeDiscovery
	if err := json.Unmarshal([]byte(out), &discovery); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "outcome.json")
	deliver := func(envelope work.ChoreOutcomeEnvelope) error {
		raw, err := json.Marshal(envelope)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		_, err = runCLI(t, choreCmd(), "deliver", "--file", path, "-o", "json")
		return err
	}

	blank := discovery.Envelope
	blank.IdempotencyKey = "findings/blank"
	blank.Findings = []work.FindingInput{{Fingerprint: "", Title: "blank"}}
	if err := deliver(blank); err == nil || !strings.Contains(err.Error(), "fingerprint is required") {
		t.Fatalf("blank fingerprint error = %v", err)
	}

	duplicate := discovery.Envelope
	duplicate.IdempotencyKey = "findings/duplicate"
	duplicate.Findings = []work.FindingInput{
		{Fingerprint: "same", Title: "first"},
		{Fingerprint: " same ", Title: "second"},
	}
	if err := deliver(duplicate); err == nil || !strings.Contains(err.Error(), "fingerprint \"same\" is repeated") {
		t.Fatalf("duplicate fingerprint error = %v", err)
	}

	valid := discovery.Envelope
	valid.IdempotencyKey = "findings/valid"
	valid.Findings = []work.FindingInput{
		{Fingerprint: "first", Title: "first"},
		{Fingerprint: "second", Title: "second"},
	}
	if err := deliver(valid); err != nil {
		t.Fatalf("valid findings delivery: %v", err)
	}
	out = mustRunCLI(t, choreCmd(), "outcomes", "--run", "1", "-o", "json")
	history := decodeNDJSON[work.ChoreOutcomeDelivery](t, out)
	if len(history) != 1 || len(history[0].Envelope.Findings) != 2 ||
		history[0].Envelope.Findings[0].Fingerprint != "first" ||
		history[0].Envelope.Findings[1].Fingerprint != "second" {
		t.Fatalf("accepted CLI envelope = %+v", history)
	}
}
