package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// recordCLI drives one check run through the real dispatch, reading the findings
// JSON from a file so stdin never has to be faked.
func recordCLI(t *testing.T, source string, findings []work.FindingInput, extra ...string) work.RecordResult {
	t.Helper()
	raw, err := json.Marshal(findings)
	if err != nil {
		t.Fatalf("marshal findings: %v", err)
	}
	path := writeTempJSON(t, raw)
	args := append([]string{"record", "--source", source, "-f", path, "-o", "json"}, extra...)
	out := mustRunCLI(t, findingCmd(), args...)
	var res work.RecordResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("parse record output %q: %v", out, err)
	}
	return res
}

func writeTempJSON(t *testing.T, raw []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "findings.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("write findings file: %v", err)
	}
	return path
}

// The listing ends with a summary record, which is not a finding, so it is cut
// before the findings are decoded.
func listCLI(t *testing.T, extra ...string) []findingIndexRecord {
	t.Helper()
	out := mustRunCLI(t, findingCmd(), append([]string{"list", "-o", "json"}, extra...)...)
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if n := len(lines); n > 0 && strings.Contains(lines[n-1], `"kind":"summary"`) {
		out = strings.Join(lines[:n-1], "\n")
	}
	return decodeNDJSON[findingIndexRecord](t, out)
}

type findingIndexRecord struct {
	ID         int64  `json:"id"`
	Title      string `json:"title"`
	Status     string `json:"status"`
	Promotable bool   `json:"promotable"`
}

func showFindingCLI(t *testing.T, id int64) work.Finding {
	t.Helper()
	out := mustRunCLI(t, findingCmd(), "show", "--id", strconv.FormatInt(id, 10), "-o", "json")
	var finding work.Finding
	if err := json.Unmarshal([]byte(out), &finding); err != nil {
		t.Fatalf("parse selected finding %q: %v", out, err)
	}
	return finding
}

func TestFindingListSupportsTicketSearchAndLimit(t *testing.T) {
	useTempWorkDB(t)
	store := openTestDBStore(t)
	ticket, err := store.CreateTicket(context.Background(), work.Ticket{Title: "finding host"})
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range []string{"first confusing handoff", "second unrelated note"} {
		if _, err := store.AddFinding(context.Background(), work.ManualFinding{
			Kind: work.FindingKindFriction, Message: message, Ticket: ticket.Key,
		}); err != nil {
			t.Fatal(err)
		}
	}
	got := listCLI(t, "--ticket", ticket.Key, "--search", "confusing", "--limit", "1")
	if len(got) != 1 || got[0].Title != "first confusing handoff" {
		t.Fatalf("narrowed findings = %+v", got)
	}
	if _, err := runCLI(t, findingCmd(), "list", "--limit", "-1"); err == nil {
		t.Fatal("negative --limit was accepted")
	}
}

// A default listing that silently drops rows would be a bounded view claiming
// to be the whole ledger, so the truncation announces itself.
func TestFindingListBoundsTheDefaultAndSaysSo(t *testing.T) {
	useTempWorkDB(t)
	store := openTestDBStore(t)
	for i := range defaultFindingListLimit + 3 {
		if _, err := store.AddFinding(context.Background(), work.ManualFinding{
			Kind: work.FindingKindFriction, Message: fmt.Sprintf("note %d", i),
		}); err != nil {
			t.Fatal(err)
		}
	}

	got := listCLI(t)
	if len(got) != defaultFindingListLimit {
		t.Errorf("default listing returned %d findings, want the %d-row bound", len(got), defaultFindingListLimit)
	}

	all := listCLI(t, "--limit", "0")
	if len(all) != defaultFindingListLimit+3 {
		t.Errorf("--limit 0 returned %d findings, want every match", len(all))
	}

	var stdout, stderr bytes.Buffer
	cmd := findingCmd()
	cmd.SetArgs([]string{"list", "-o", "json"})
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	var summary struct {
		Kind      string `json:"kind"`
		Returned  int    `json:"returned"`
		Limit     int    `json:"limit"`
		Truncated bool   `json:"truncated"`
	}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &summary); err != nil {
		t.Fatalf("last JSON line is not a summary record: %v\n%s", err, lines[len(lines)-1])
	}
	if summary.Kind != "summary" || !summary.Truncated ||
		summary.Returned != defaultFindingListLimit || summary.Limit != defaultFindingListLimit {
		t.Errorf("summary = %+v, want a truncated %d-row report", summary, defaultFindingListLimit)
	}
	if stderr.Len() != 0 {
		t.Errorf("the JSON lane wrote to stderr as well: %q", stderr.String())
	}
}

// A reader that captures only stdout must still learn the listing was cut, so
// the signal rides the record stream rather than stderr.
func TestFindingListJSONSummarySaysSoWhenNothingWasCut(t *testing.T) {
	useTempWorkDB(t)
	store := openTestDBStore(t)
	if _, err := store.AddFinding(context.Background(), work.ManualFinding{
		Kind: work.FindingKindFriction, Message: "only one",
	}); err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	cmd := findingCmd()
	cmd.SetArgs([]string{"list", "-o", "json"})
	cmd.SetOut(&stdout)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	var summary struct {
		Kind      string `json:"kind"`
		Returned  int    `json:"returned"`
		Truncated bool   `json:"truncated"`
	}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &summary); err != nil {
		t.Fatalf("last JSON line is not a summary record: %v", err)
	}
	if summary.Kind != "summary" || summary.Truncated || summary.Returned != 1 {
		t.Errorf("summary = %+v, want one row and truncated false", summary)
	}
}

func TestRecordRefusesToResolveWhenTheCheckCouldNotRun(t *testing.T) {
	useTempWorkDB(t)
	breach := []work.FindingInput{{Fingerprint: "stale:sparkwing", Title: "pin behind", Severity: "medium"}}
	recordCLI(t, "deps", breach)

	out := mustRunCLI(t, findingCmd(), "record", "--source", "deps",
		"--could-not-run", "module proxy unreachable", "-o", "json")
	var res work.RecordResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("parse record output %q: %v", out, err)
	}
	if res.Outcome != work.CheckCouldNotRun {
		t.Errorf("outcome = %q, want could not run", res.Outcome)
	}
	if res.Resolved != 0 {
		t.Fatalf("a blind run resolved %d findings", res.Resolved)
	}
	open := listCLI(t)
	if len(open) != 1 || open[0].Status != work.FindingOpen {
		t.Errorf("ledger = %+v, want the breach still open", open)
	}
}

func TestRecordNamesTheHarnessFindingTheBlindStreakJustRaised(t *testing.T) {
	useTempWorkDB(t)
	for range work.SustainRuns - 1 {
		mustRunCLI(t, findingCmd(), "record", "--source", "vault-sweep",
			"--could-not-run", "no such file: /old/path.sh", "-o", "json")
	}

	human := mustRunCLI(t, findingCmd(), "record", "--source", "vault-sweep",
		"--could-not-run", "no such file: /old/path.sh", "-o", "pretty")
	for _, want := range []string{work.HarnessFingerprint("vault-sweep"), "1 sustained"} {
		if !strings.Contains(human, want) {
			t.Errorf("record output %q missing %q", human, want)
		}
	}
}

func TestRecordRefusesAFindingsFileForARunThatNeverRan(t *testing.T) {
	useTempWorkDB(t)
	path := writeTempJSON(t, []byte(`[]`))
	_, err := runCLI(t, findingCmd(), "record", "--source", "deps",
		"--could-not-run", "proxy unreachable", "-f", path)
	if err == nil {
		t.Fatal("expected --could-not-run and --file to be refused together")
	}
	if !strings.Contains(err.Error(), "contradict") {
		t.Errorf("error = %q, want it to name the contradiction", err)
	}
}

func TestPromoteRefusesASampleAndAcceptsASustainedBreach(t *testing.T) {
	useTempWorkDB(t)
	breach := []work.FindingInput{{Fingerprint: "lcp:/search", Title: "over budget", Severity: "high"}}
	recordCLI(t, "ui-perf", breach)

	id := strconv.FormatInt(listCLI(t)[0].ID, 10)
	_, err := runCLI(t, findingCmd(), "promote", "--id", id, "-o", "plain")
	if err == nil {
		t.Fatal("expected the promotion gate to refuse a single sample")
	}
	if !strings.Contains(err.Error(), "sustain 1/3") {
		t.Errorf("refusal = %q, want it to name the distance to the threshold", err)
	}

	forced := mustRunCLI(t, findingCmd(), "promote", "--id", id, "--force", "-o", "plain")
	if !strings.HasPrefix(strings.TrimSpace(forced), "BW-") {
		t.Errorf("forced promote printed %q, want a ticket key", forced)
	}
}

func TestSustainedListsOnlyWhatTheGateWouldLetThrough(t *testing.T) {
	useTempWorkDB(t)
	persistent := work.FindingInput{Fingerprint: "old", Title: "persistent", Severity: "high"}
	for range work.SustainRuns {
		recordCLI(t, "audit", []work.FindingInput{persistent})
	}
	recordCLI(t, "audit", []work.FindingInput{
		persistent,
		{Fingerprint: "new", Title: "fresh sample", Severity: "critical"},
	})

	sustained := listCLI(t, "--sustained")
	if len(sustained) != 1 {
		t.Fatalf("--sustained = %+v, want only the persistent finding", sustained)
	}
	if !sustained[0].Promotable || showFindingCLI(t, sustained[0].ID).Fingerprint != "old" {
		t.Errorf("--sustained = %+v, want the promotable persistent finding", sustained)
	}
	if len(listCLI(t)) != 2 {
		t.Error("the fresh sample vanished from the unfiltered ledger")
	}
}

func TestSourcesShowsACheckThatHasStoppedRunning(t *testing.T) {
	useTempWorkDB(t)
	recordCLI(t, "healthy", nil)
	for range work.SustainRuns {
		mustRunCLI(t, findingCmd(), "record", "--source", "vault-sweep",
			"--could-not-run", "no such file: /old/path.sh", "-o", "json")
	}

	out := mustRunCLI(t, findingCmd(), "sources", "-o", "json")
	sources := decodeNDJSON[work.CheckSource](t, out)
	byName := map[string]work.CheckSource{}
	for _, c := range sources {
		byName[c.Source] = c
	}
	if got := byName["healthy"]; got.Outcome != work.CheckPassed || got.BlindRuns != 0 {
		t.Errorf("healthy = %+v", got)
	}
	got := byName["vault-sweep"]
	if got.Outcome != work.CheckCouldNotRun || got.BlindRuns != work.SustainRuns {
		t.Errorf("vault-sweep = %+v, want a blind streak", got)
	}

	human := mustRunCLI(t, findingCmd(), "sources", "-o", "pretty")
	if !strings.Contains(human, "could not run") || !strings.Contains(human, "/old/path.sh") {
		t.Errorf("sources output = %q, want the outcome and the cause", human)
	}

	harness := listCLI(t, "--source", "vault-sweep")
	if len(harness) != 1 {
		t.Fatalf("findings = %+v, want one against the harness", harness)
	}
	if !harness[0].Promotable || showFindingCLI(t, harness[0].ID).Fingerprint != work.HarnessFingerprint("vault-sweep") {
		t.Errorf("findings = %+v, want one against the harness", harness)
	}
}

func TestFindingRegisteredAtRoot(t *testing.T) {
	root := newRootCmd()
	for _, c := range root.Commands() {
		if c.Name() == "finding" {
			if c.Hidden {
				t.Fatal("root finding command is hidden")
			}
			return
		}
	}
	t.Fatal("no top-level `finding` command on the root")
}

func TestFindingAddRoundTrip(t *testing.T) {
	useTempWorkDB(t)

	out := mustRunCLI(t, findingCmd(), "add", "-k", "docs-drift",
		"-m", "serve page names the old port", "-l", "docs", "-l", "serve", "-r", "bitwing", "-o", "json")
	var fnd work.Finding
	if err := json.Unmarshal([]byte(out), &fnd); err != nil {
		t.Fatalf("add output not JSON: %v", err)
	}
	if fnd.Kind != "docs-drift" || fnd.Severity != work.SeverityMedium || fnd.Source != work.FindingSourceManual {
		t.Errorf("finding = %+v, want docs-drift medium manual", fnd)
	}
	if !strings.HasPrefix(fnd.Fingerprint, "manual:docs-drift:") {
		t.Errorf("fingerprint = %q", fnd.Fingerprint)
	}
	if len(fnd.Labels) != 2 {
		t.Errorf("labels = %v, want two", fnd.Labels)
	}

	if got := listCLI(t, "-k", "docs-drift", "-l", "docs", "-r", "bitwing"); len(got) != 1 || got[0].ID != fnd.ID {
		t.Errorf("filtered list = %+v, want the added finding", got)
	}
	if got := listCLI(t, "-k", "bug"); len(got) != 0 {
		t.Errorf("kind=bug list = %+v, want empty", got)
	}

	if _, err := runCLI(t, findingCmd(), "add", "-m", "no kind"); err == nil {
		t.Error("add without -k should fail")
	}
	if _, err := runCLI(t, findingCmd(), "add", "-k", "bug"); err == nil {
		t.Error("add without -m should fail")
	}
}

func TestFrictionIsARegularFindingKind(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, findingCmd(), "add", "-k", "friction", "-m", "slow pre-push gate", "-l", "tooling", "-o", "plain")
	mustRunCLI(t, findingCmd(), "add", "-k", "friction", "-m", "ambiguous handoff", "-l", "process", "-o", "plain")

	got := listCLI(t, "-k", "friction")
	if len(got) != 2 {
		t.Fatalf("kind=friction findings = %+v, want both entries", got)
	}

	newest, oldest := showFindingCLI(t, got[0].ID), showFindingCLI(t, got[1].ID)
	if !slices.Contains(newest.Labels, "process") || !slices.Contains(oldest.Labels, "tooling") {
		t.Errorf("friction labels = %v, %v; want process, tooling (newest first)", newest.Labels, oldest.Labels)
	}
	if filtered := listCLI(t, "-k", "friction", "-l", "tooling"); len(filtered) != 1 || filtered[0].ID != oldest.ID {
		t.Errorf("label-filtered friction = %+v, want the tooling finding", filtered)
	}
}
