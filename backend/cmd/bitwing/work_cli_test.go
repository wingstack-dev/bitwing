package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/work"

	"gopkg.in/yaml.v3"
)

func useTempWorkDB(t *testing.T) {
	t.Helper()
	t.Setenv("BITWING_DB", filepath.Join(t.TempDir(), "test.db"))
	t.Setenv("BITWING_AGENT", "test-agent")
}

func openTestDBStore(t *testing.T) *work.Store {
	t.Helper()
	store, err := openLocalStore(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

// runCLI returns stdout only; error and usage text goes to a separate
// buffer so JSON output stays parseable.
func runCLI(t *testing.T, cmd *cli.Command, args ...string) (string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func mustRunCLI(t *testing.T, cmd *cli.Command, args ...string) string {
	t.Helper()
	out, err := runCLI(t, cmd, args...)
	if err != nil {
		t.Fatalf("%s %s: %v\n%s", cmd.Name(), strings.Join(args, " "), err, out)
	}
	return out
}

// decodeNDJSON decodes each line on its own rather than the stream as a whole,
// which is the property the format exists for: N lines are N whole records.
func decodeNDJSON[T any](t *testing.T, out string) []T {
	t.Helper()
	records := []T{}
	for i, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if line == "" {
			continue
		}
		var rec T
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("line %d is not a parseable record: %v\n%s", i+1, err, line)
		}
		records = append(records, rec)
	}
	return records
}

func TestTicketEventsCLI(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, ticketCmd(), "create", "-t", "Event ticket", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "status", "-i", "BW-1", "-s", "in_flight", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "status", "-i", "BW-1", "-s", "done", "-o", "plain")

	out := mustRunCLI(t, ticketCmd(), "events", "-i", "BW-1", "-o", "json")
	events := decodeNDJSON[work.TicketEvent](t, out)
	if len(events) != 2 {
		t.Fatalf("events = %d, want two status transitions: %+v", len(events), events)
	}
	if events[0].Kind != work.EventStatus || events[0].To != "in_flight" || events[0].Actor != "test-agent" {
		t.Errorf("event[0] = %+v, want status to in_flight by test-agent", events[0])
	}
	if events[1].Kind != work.EventStatus || events[1].To != "done" {
		t.Errorf("event[1] = %+v, want status to done", events[1])
	}
}

// The turn is a stored column, so it has to survive the ordinary status path and
// not just a workflow transition.
func TestTicketStatusMoveSeatsTheTurnCLI(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, ticketCmd(), "create", "-t", "Turn ticket", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "status", "-i", "BW-1", "-s", "in_flight", "-o", "plain")

	out := mustRunCLI(t, ticketCmd(), "show", "-i", "BW-1", "-o", "json")
	var live work.Ticket
	if err := json.Unmarshal([]byte(out), &live); err != nil {
		t.Fatalf("show output is not JSON: %v\n%s", err, out)
	}
	if live.Turn != work.TurnAgent {
		t.Errorf("in-flight turn = %q, want %q", live.Turn, work.TurnAgent)
	}

	mustRunCLI(t, ticketCmd(), "status", "-i", "BW-1", "-s", "done", "-o", "plain")
	out = mustRunCLI(t, ticketCmd(), "show", "-i", "BW-1", "-o", "json")
	var landed work.Ticket
	if err := json.Unmarshal([]byte(out), &landed); err != nil {
		t.Fatalf("show output is not JSON: %v\n%s", err, out)
	}
	if landed.Turn != work.TurnNone {
		t.Errorf("done turn = %q, want nobody's", landed.Turn)
	}
}

func TestTicketStatusAuthorizedByCLI(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, ticketCmd(), "create", "-t", "Owner decision", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "status", "-i", "BW-1", "-s", "cancelled",
		"--reason", "superseded", "--authorized-by", "ledger-owner (session 4656)", "-o", "plain")

	out := mustRunCLI(t, ticketCmd(), "events", "-i", "BW-1", "-o", "json")
	events := decodeNDJSON[work.TicketEvent](t, out)
	if len(events) != 1 {
		t.Fatalf("events = %d, want one status event: %+v", len(events), events)
	}
	e := events[0]
	if e.Kind != work.EventStatus || e.To != "cancelled" {
		t.Errorf("event = %+v, want status to cancelled", e)
	}
	if e.Actor != "test-agent" {
		t.Errorf("actor (executed_by) = %q, want test-agent", e.Actor)
	}
	if e.AuthorizedBy != "ledger-owner (session 4656)" {
		t.Errorf("authorized_by = %q, want the named human", e.AuthorizedBy)
	}
}

func TestTicketCancelRequiresReason(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, ticketCmd(), "create", "-t", "obsolete work", "-o", "plain")
	if _, err := runCLI(t, ticketCmd(), "status", "-i", "BW-1", "-s", "cancelled", "-o", "plain"); err == nil {
		t.Fatal("cancelling without --reason was accepted")
	}
	out := mustRunCLI(t, ticketCmd(), "show", "-i", "BW-1", "-o", "json")
	var untouched work.Ticket
	if err := json.Unmarshal([]byte(out), &untouched); err != nil {
		t.Fatalf("show output is not JSON: %v\n%s", err, out)
	}
	if untouched.Status == work.StatusCancelled {
		t.Error("the rejected cancel still moved the ticket")
	}
}

func TestTicketCancelRecordsAndShowsReason(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, ticketCmd(), "create", "-t", "obsolete work", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "status", "-i", "BW-1", "-s", "cancelled",
		"--reason", "the daemon it patched is gone", "-o", "plain")

	out := mustRunCLI(t, ticketCmd(), "show", "-i", "BW-1", "-o", "json")
	var cancelled work.Ticket
	if err := json.Unmarshal([]byte(out), &cancelled); err != nil {
		t.Fatalf("show output is not JSON: %v\n%s", err, out)
	}
	if cancelled.Status != work.StatusCancelled {
		t.Fatalf("status = %q, want cancelled", cancelled.Status)
	}
	if cancelled.CancelReason != "the daemon it patched is gone" {
		t.Errorf("cancel_reason = %q, want the recorded why", cancelled.CancelReason)
	}
	pretty := mustRunCLI(t, ticketCmd(), "show", "-i", "BW-1", "-o", "pretty")
	if !strings.Contains(pretty, "cancelled: the daemon it patched is gone") {
		t.Errorf("show output hides the reason: %q", pretty)
	}
}

func TestTicketReopenClearsTheReasonThroughTheCLI(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, ticketCmd(), "create", "-t", "revived work", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "status", "-i", "BW-1", "-s", "cancelled", "--reason", "superseded", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "status", "-i", "BW-1", "-s", "ready", "-o", "plain")

	out := mustRunCLI(t, ticketCmd(), "show", "-i", "BW-1", "-o", "json")
	var revived work.Ticket
	if err := json.Unmarshal([]byte(out), &revived); err != nil {
		t.Fatalf("show output is not JSON: %v\n%s", err, out)
	}
	if revived.CancelReason != "" {
		t.Errorf("cancel_reason = %q, want it cleared on reopen", revived.CancelReason)
	}
	pretty := mustRunCLI(t, ticketCmd(), "show", "-i", "BW-1", "-o", "pretty")
	if strings.Contains(pretty, "cancelled: superseded") {
		t.Errorf("show still prints the old reason: %q", pretty)
	}
}

func TestTicketReasonRejectedOutsideCancel(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, ticketCmd(), "create", "-t", "live work", "-o", "plain")
	if _, err := runCLI(t, ticketCmd(), "status", "-i", "BW-1", "-s", "ready",
		"--reason", "not a cancellation", "-o", "plain"); err == nil {
		t.Fatal("--reason was accepted on a non-cancelling move")
	}
}

func TestTicketCreateShowJSON(t *testing.T) {
	useTempWorkDB(t)

	body := "## Summary\nthe body\n## What\nwork\n## Why\nvalue"
	out := mustRunCLI(t, ticketCmd(),
		"create", "-t", "Test ticket", "-p", "P1", "-l", "cli", "-r", "bitwing", "-b", body, "-o", "json")
	var created work.Ticket
	if err := json.Unmarshal([]byte(out), &created); err != nil {
		t.Fatalf("create output is not JSON: %v\n%s", err, out)
	}
	if created.Key != "BW-1" || created.Priority != "P1" || created.Repo != "bitwing" {
		t.Errorf("created = %+v", created)
	}
	if created.Turn != work.TurnAgent {
		t.Fatalf("a fresh ticket waits on the agent, got turn %q", created.Turn)
	}

	mustRunCLI(t, ticketCmd(), "comment", "-i", "BW-1", "-m", "first note", "-o", "plain")

	out = mustRunCLI(t, ticketCmd(), "show", "-i", "BW-1", "-o", "json")
	var shown struct {
		work.Ticket
		Comments []work.Comment `json:"comments"`
	}
	if err := json.Unmarshal([]byte(out), &shown); err != nil {
		t.Fatalf("show output is not JSON: %v\n%s", err, out)
	}
	if shown.Body != body || len(shown.Comments) != 1 || shown.Comments[0].Author != "test-agent" {
		t.Errorf("shown = %+v", shown)
	}
}

func TestTicketListPlainAndFilters(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, ticketCmd(), "create", "-t", "a", "-l", "x", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "create", "-t", "b", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "status", "-i", "BW-2", "-s", "done", "-o", "plain")

	out := mustRunCLI(t, ticketCmd(), "list", "-o", "plain")
	if strings.TrimSpace(out) != "BW-1" {
		t.Errorf("default list = %q, want only BW-1 (done hidden)", out)
	}
	out = mustRunCLI(t, ticketCmd(), "list", "--all", "-o", "plain")
	if !strings.Contains(out, "BW-2") {
		t.Errorf("--all list = %q, want BW-2 included", out)
	}
	out = mustRunCLI(t, ticketCmd(), "list", "-l", "x", "-o", "plain")
	if strings.TrimSpace(out) != "BW-1" {
		t.Errorf("label filter = %q, want BW-1", out)
	}
}

func TestTicketListGroupFilter(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, ticketCmd(), "create", "-t", "grouped", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "create", "-t", "ungrouped", "-o", "plain")
	mustRunCLI(t, groupCmd(), "create", "-t", "feature x")
	mustRunCLI(t, groupCmd(), "add", "-g", "G-1", "-t", "BW-1")

	out := mustRunCLI(t, ticketCmd(), "list", "-g", "G-1", "-o", "plain")
	if strings.TrimSpace(out) != "BW-1" {
		t.Errorf("group filter = %q, want only BW-1", out)
	}

	pretty := mustRunCLI(t, ticketCmd(), "list", "-o", "pretty")
	if !strings.Contains(pretty, "GROUP") || !strings.Contains(pretty, "G-1") {
		t.Errorf("pretty list missing GROUP column or key:\n%s", pretty)
	}

	if _, err := runCLI(t, ticketCmd(), "list", "-g", "bogus", "-o", "plain"); err == nil {
		t.Error("expected error for malformed group key")
	}
}

func TestTicketInvalidInputsFail(t *testing.T) {
	useTempWorkDB(t)

	if _, err := runCLI(t, ticketCmd(), "create", "-t", "x", "-p", "P9", "-o", "plain"); err == nil {
		t.Error("expected error for invalid priority")
	}
	if _, err := runCLI(t, ticketCmd(), "create", "-o", "plain"); err == nil {
		t.Error("expected error for missing --title")
	}
	if _, err := runCLI(t, ticketCmd(), "status", "-i", "BW-1", "-s", "bogus", "-o", "plain"); err == nil {
		t.Error("expected error for invalid status")
	}
	if _, err := runCLI(t, ticketCmd(), "show", "-i", "BW-99", "-o", "plain"); err == nil {
		t.Error("expected error for missing ticket")
	}
	if _, err := runCLI(t, ticketCmd(), "show", "-i", "nonsense", "-o", "plain"); err == nil {
		t.Error("expected error for malformed key")
	}
	if _, err := runCLI(t, ticketCmd(), "edit", "-i", "BW-1", "-o", "plain"); err == nil {
		t.Error("expected error for edit with no fields")
	}
}

func TestTicketCloseAsDuplicate(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, ticketCmd(), "create", "-t", "survivor", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "create", "-t", "dup", "-o", "plain")

	out := mustRunCLI(t, ticketCmd(), "close", "-i", "BW-2", "--duplicate-of", "BW-1", "-o", "json")
	var closed work.Ticket
	if err := json.Unmarshal([]byte(out), &closed); err != nil {
		t.Fatalf("close output is not JSON: %v\n%s", err, out)
	}
	if closed.Status != "cancelled" || closed.DuplicateOf != "BW-1" {
		t.Errorf("closed = %+v, want cancelled duplicate of BW-1", closed)
	}

	dupShow := mustRunCLI(t, ticketCmd(), "show", "-i", "BW-2", "-o", "pretty")
	if !strings.Contains(dupShow, "duplicate of") || !strings.Contains(dupShow, "BW-1") {
		t.Errorf("dup show missing redirect: %q", dupShow)
	}
	survShow := mustRunCLI(t, ticketCmd(), "show", "-i", "BW-1", "-o", "json")
	var survivor work.Ticket
	if err := json.Unmarshal([]byte(survShow), &survivor); err != nil {
		t.Fatalf("survivor show not JSON: %v\n%s", err, survShow)
	}
	if len(survivor.Duplicates) != 1 || survivor.Duplicates[0] != "BW-2" {
		t.Errorf("survivor duplicates = %v, want [BW-2]", survivor.Duplicates)
	}

	if _, err := runCLI(t, ticketCmd(), "close", "-i", "BW-2", "-o", "plain"); err == nil {
		t.Error("expected error when --duplicate-of is missing")
	}
}

func TestTicketLabelAddRemove(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, ticketCmd(), "create", "-t", "x", "-o", "plain")
	out := mustRunCLI(t, ticketCmd(), "label", "-i", "BW-1", "-l", "one", "-l", "two", "-o", "plain")
	if !strings.Contains(out, "one") || !strings.Contains(out, "two") {
		t.Errorf("labels after add = %q", out)
	}
	out = mustRunCLI(t, ticketCmd(), "label", "-i", "BW-1", "-l", "one", "--rm", "-o", "plain")
	if strings.Contains(out, "one") || !strings.Contains(out, "two") {
		t.Errorf("labels after rm = %q", out)
	}
}

func TestInfoJSONAndForAgent(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, ticketCmd(), "create", "-t", "x", "-o", "plain")
	out := mustRunCLI(t, infoCmd(), "-o", "json")
	if strings.Contains(out, `"live_agents"`) {
		t.Fatalf("normal info includes live_agents:\n%s", out)
	}
	var report struct {
		DB        string         `json:"db"`
		Tickets   map[string]int `json:"tickets"`
		NextSteps []struct {
			Command string `json:"command"`
		} `json:"next_steps"`
		ForAgents []string `json:"for_agents"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("info output not JSON: %v\n%s", err, out)
	}
	if report.Tickets["triage"] != 1 || len(report.NextSteps) == 0 {
		t.Errorf("report = %+v", report)
	}
	foundSearch := false
	for _, step := range report.NextSteps {
		if strings.HasPrefix(step.Command, "bitwing ticket list -q") {
			foundSearch = true
			if step.Command != `bitwing ticket list -q "<query>"` {
				t.Errorf("search next step = %q, want installed -q syntax", step.Command)
			}
		}
		if strings.HasPrefix(step.Command, "bitwing search") {
			t.Errorf("next step %q still advertises the removed search command", step.Command)
		}
	}
	if !foundSearch {
		t.Error("info next steps omit ticket list -q search")
	}
	pretty := mustRunCLI(t, infoCmd(), "-o", "pretty")
	if strings.Contains(pretty, "live agents") {
		t.Fatalf("normal pretty info includes live agents:\n%s", pretty)
	}
	for _, command := range append(report.ForAgents, func() []string {
		commands := make([]string, 0, len(report.NextSteps))
		for _, step := range report.NextSteps {
			commands = append(commands, step.Command)
		}
		return commands
	}()...) {
		for _, previous := range []string{"agent ", "workon", "finish", "finalize", "drain-queue"} {
			if strings.Contains(command, previous) {
				t.Errorf("info discovery still advertises %q in %q", previous, command)
			}
		}
	}

	out = mustRunCLI(t, infoCmd(), "--for-agent", "-o", "json")
	var document struct{ Kind, Text string }
	if err := json.Unmarshal([]byte(out), &document); err != nil || document.Kind != "document" {
		t.Fatalf("agent orientation is not a document: %v\n%s", err, out)
	}
	out = document.Text
	if plain := mustRunCLI(t, infoCmd(), "--for-agent", "-o", "plain"); plain != out {
		t.Fatalf("plain agent orientation differs from document text:\n%s", plain)
	}
	for _, want := range []string{"bitwing info -o json", "bitwing ticket evidence", "bitwing ticket list -q <query>", "BITWING_AGENT"} {
		if !strings.Contains(out, want) {
			t.Errorf("--for-agent block missing %q", want)
		}
	}
	if strings.Contains(out, "bitwing search") {
		t.Fatalf("--for-agent still publishes the removed search command:\n%s", out)
	}
	for _, previous := range []string{"ticket workon", "ticket finish", "ticket finalize", "ticket drain-queue", "agent start"} {
		if strings.Contains(out, previous) {
			t.Errorf("--for-agent still publishes previous factory surface %q:\n%s", previous, out)
		}
	}
}

func TestInfoLeadsNextStepsWithDueTicketsOnlyWhenOneIsDue(t *testing.T) {
	useTempWorkDB(t)
	const dueStep = "bitwing ticket list --due-within 7"
	info := func() infoReport {
		t.Helper()
		var report infoReport
		if err := json.Unmarshal([]byte(mustRunCLI(t, infoCmd(), "-o", "json")), &report); err != nil {
			t.Fatal(err)
		}
		return report
	}

	mustRunCLI(t, ticketCmd(), "create", "-t", "undated", "-o", "plain")
	quiet := info()
	if quiet.DueSoon != 0 {
		t.Fatalf("due_soon = %d with nothing due", quiet.DueSoon)
	}
	for _, step := range quiet.NextSteps {
		if step.Command == dueStep {
			t.Fatalf("info offers %q with nothing due", dueStep)
		}
	}

	due := time.Now().UTC().AddDate(0, 0, 3).Format(work.DateLayout)
	mustRunCLI(t, ticketCmd(), "create", "-t", "rotate the deploy key", "--due", due, "-o", "plain")
	report := info()
	if report.DueSoon != 1 {
		t.Fatalf("due_soon = %d, want 1", report.DueSoon)
	}
	if report.NextSteps[0].Command != dueStep || report.NextSteps[0].Purpose != "1 ticket overdue or due within 7 days" {
		t.Fatalf("first next step = %+v, want the due-soon listing", report.NextSteps[0])
	}
}

func TestTicketExport(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, ticketCmd(), "create", "-t", "Exportable", "-p", "P0", "-l", "gov", "-b", "## Summary\ndetails\n## What\nw\n## Why\nv", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "comment", "-i", "BW-1", "-m", "a note", "-o", "plain")

	md := mustRunCLI(t, newRootCmd(), "ticket", "export", "-o", "plain")
	for _, want := range []string{"## BW-1 Exportable", "- priority: P0", "details", "**test-agent**", "a note"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown export missing %q:\n%s", want, md)
		}
	}

	out := mustRunCLI(t, newRootCmd(), "ticket", "export", "--format", "yaml", "-o", "plain")
	var snapshot []struct {
		ID       string `yaml:"id"`
		Comments []struct {
			Body string `yaml:"body"`
		} `yaml:"comments"`
	}
	if err := yaml.Unmarshal([]byte(out), &snapshot); err != nil {
		t.Fatalf("yaml export invalid: %v\n%s", err, out)
	}
	if len(snapshot) != 1 || snapshot[0].ID != "BW-1" || len(snapshot[0].Comments) != 1 {
		t.Errorf("yaml snapshot = %+v", snapshot)
	}

	if _, err := runCLI(t, newRootCmd(), "ticket", "export", "--format", "xml"); err == nil {
		t.Error("expected error for invalid format")
	}
}

func TestTicketCreateFilesIntoGroup(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, groupCmd(), "create", "-t", "cli audit", "-r", "bitwing")

	out := mustRunCLI(t, ticketCmd(), "create", "-t", "audit the flags", "-g", "G-1", "-r", "sparkwing", "-o", "json")
	var created work.Ticket
	if err := json.Unmarshal([]byte(out), &created); err != nil {
		t.Fatalf("create output is not JSON: %v\n%s", err, out)
	}
	if created.Group != "G-1" {
		t.Errorf("group = %q, want G-1", created.Group)
	}
	if created.Repo != "sparkwing" {
		t.Errorf("repo = %q, want the ticket's own repo kept", created.Repo)
	}

	out = mustRunCLI(t, groupCmd(), "show", "-g", "G-1", "-o", "json")
	var node work.GroupNode
	if err := json.Unmarshal([]byte(out), &node); err != nil {
		t.Fatalf("show output is not JSON: %v\n%s", err, out)
	}
	if len(node.Tickets) != 1 || node.Tickets[0].Key != created.Key {
		t.Errorf("group tickets = %+v, want just %s", node.Tickets, created.Key)
	}

	out = mustRunCLI(t, ticketCmd(), "create", "-t", "pretty", "-g", "1", "-o", "pretty")
	if !strings.Contains(out, "G-1") {
		t.Errorf("pretty output = %q, want the group named", out)
	}
}

func TestTicketCreateRefusesAMissingGroup(t *testing.T) {
	useTempWorkDB(t)

	if _, err := runCLI(t, ticketCmd(), "create", "-t", "orphan", "-g", "G-9", "-o", "plain"); err == nil {
		t.Fatal("expected an error for a group that does not exist")
	} else if !strings.Contains(err.Error(), "G-9") {
		t.Errorf("error = %v, want it to name G-9", err)
	}
	out := mustRunCLI(t, ticketCmd(), "list", "--all", "-o", "json")
	if tickets := decodeNDJSON[work.Ticket](t, out); len(tickets) != 0 {
		t.Errorf("tickets = %+v, want the refused create to leave none", tickets)
	}
}
