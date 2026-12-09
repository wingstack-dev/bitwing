package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// assertNDJSON fails unless out is newline-delimited JSON: nothing wraps the
// stream, and every line parses on its own. The contract it pins is that a
// command that lists things emits one record per line; the checks below call it
// against the commands themselves, because a correct helper proves nothing about
// which commands call it.
func assertNDJSON(t *testing.T, label, out string) int {
	t.Helper()
	if strings.HasPrefix(strings.TrimSpace(out), "[") {
		t.Fatalf("%s emitted a JSON array, not a record stream:\n%s", label, out)
	}
	n := 0
	for i, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			t.Fatalf("%s line %d is indented, so a record spans lines:\n%s", label, i+1, out)
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("%s line %d does not parse on its own: %v\n%s", label, i+1, err, line)
		}
		n++
	}
	return n
}

// Take the first five lines the way a caller with a finite context does, and
// get five whole tickets.
func TestTicketListJSONSurvivesHead(t *testing.T) {
	useTempWorkDB(t)
	for _, title := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		mustRunCLI(t, ticketCmd(), "create", "-t", title, "-o", "plain")
	}

	out := mustRunCLI(t, ticketCmd(), "list", "-o", "json")
	if got := assertNDJSON(t, "ticket list", out); got != 7 {
		t.Fatalf("ticket list emitted %d records, want 7", got)
	}

	head := strings.SplitN(out, "\n", 6)[:5]
	for i, line := range head {
		var ticket work.Ticket
		if err := json.Unmarshal([]byte(line), &ticket); err != nil {
			t.Fatalf("head -5 line %d is not a whole ticket: %v\n%s", i+1, err, line)
		}
		if ticket.Key == "" || ticket.Title == "" {
			t.Errorf("head -5 line %d decoded to a hollow ticket: %+v", i+1, ticket)
		}
	}
}

// An empty listing is a legitimate result: the point is that whatever comes out
// is a stream.
func TestListCommandsEmitNDJSON(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "listed", "-r", "bitwing", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "status", "-i", "BW-1", "-s", "in_flight", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "delivery", "declare", "-i", "BW-1", "-r", "bitwing", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "escalation", "raise", "-i", "BW-1", "-m", "which way?", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "ext", "set", "-i", "BW-1", "--ns", "ci", "--data", `{"run":1}`, "-o", "plain")
	mustRunCLI(t, findingCmd(), "add", "-m", "a finding", "-k", "docs-drift", "-o", "plain")
	mustRunCLI(t, activityCmd(), "add", "-m", "did a thing", "-k", "config", "-o", "plain")
	mustRunCLI(t, groupCmd(), "create", "-t", "a group", "-o", "plain")

	cases := []struct {
		label string
		cmd   func() *cli.Command
		args  []string
	}{
		{"ticket list", ticketCmd, []string{"list"}},
		{"ticket queue", ticketCmd, []string{"queue"}},
		{"ticket events", ticketCmd, []string{"events", "-i", "BW-1"}},
		{"ticket timeline", ticketCmd, []string{"timeline", "-i", "BW-1"}},
		{"ticket history", ticketCmd, []string{"history", "-i", "BW-1"}},
		{"ticket ext list", ticketCmd, []string{"ext", "list", "-i", "BW-1"}},
		{"ticket delivery list", ticketCmd, []string{"delivery", "list", "-i", "BW-1"}},
		{"ticket escalation list", ticketCmd, []string{"escalation", "list", "-i", "BW-1"}},
		{"ticket transitions", ticketCmd, []string{"transitions", "-i", "BW-1"}},
		{"ticket transition-occurrences", ticketCmd, []string{"transition-occurrences", "-i", "BW-1"}},
		{"ticket stage list", ticketCmd, []string{"stage", "list", "-i", "BW-1"}},
		{"finding list", findingCmd, []string{"list"}},
		{"finding sources", findingCmd, []string{"sources"}},
		{"chore list", choreCmd, []string{"list"}},
		{"chore due", choreCmd, []string{"due"}},
		{"chore runs", choreCmd, []string{"runs"}},
		{"chore outcomes", choreCmd, []string{"outcomes"}},
		{"chore scheduler status", choreCmd, []string{"scheduler", "status"}},
		{"group tree", groupCmd, []string{"tree"}},
		{"tools activity list", activityCmd, []string{"list"}},
		{"ticket workflow list", ticketWorkflowCmd, []string{"list"}},
		{"delivery-profile list", deliveryProfileCmd, []string{"list"}},
		{"docs", docsCmd, nil},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			out := mustRunCLI(t, tc.cmd(), append(tc.args, "-o", "json")...)
			assertNDJSON(t, tc.label, out)
		})
	}
}

// A listing's non-record fact leads as its own line, told apart by `kind`
// rather than by position.
func TestInboxStreamsASummaryLineThenItems(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "needs a call", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "escalation", "raise", "-i", "BW-1", "-m", "which way?", "-o", "plain")

	out := mustRunCLI(t, inboxCmd(), "-o", "json")
	if n := assertNDJSON(t, "inbox", out); n < 2 {
		t.Fatalf("inbox emitted %d lines, want a summary and at least one item:\n%s", n, out)
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")

	var summary inboxSummary
	if err := json.Unmarshal([]byte(lines[0]), &summary); err != nil {
		t.Fatalf("summary line: %v\n%s", err, lines[0])
	}
	if summary.Kind != inboxKindSummary {
		t.Errorf("first line kind = %q, want %q", summary.Kind, inboxKindSummary)
	}
	if summary.ItemCount != len(lines)-1 {
		t.Errorf("summary item_count = %d but %d item lines followed", summary.ItemCount, len(lines)-1)
	}

	items := decodeNDJSON[work.AttentionItem](t, strings.Join(lines[1:], "\n"))
	for i, it := range items {
		if it.Kind != work.AwaitDecision && it.Kind != work.AwaitAck {
			t.Errorf("item %d kind = %q, want the attention kind the item carried before", i, it.Kind)
		}
		if it.Action == "" {
			t.Errorf("item %d lost its action: %+v", i, it)
		}
	}
}

// The moment an attention kind is spelled "summary", a consumer can no longer
// tell the head line from a row.
func TestInboxSummaryKindIsReserved(t *testing.T) {
	for _, k := range []work.AwaitKind{work.AwaitDecision, work.AwaitAck} {
		if string(k) == inboxKindSummary {
			t.Errorf("attention kind %q collides with the inbox stream's summary discriminator", k)
		}
	}
}

// A listing carries what a reader needs to choose; the read verb carries the
// content. Bodies were 79% of a 746KB ticket listing.
func TestTicketIndexDropsTheBodyAndTheRestatedWorkflowNode(t *testing.T) {
	tickets := []work.Ticket{{
		Key: "BW-1", Title: "A ticket", Body: "## Summary\n\na long body",
		Status: "triage", Priority: "p2", Repo: "bitwing", Labels: []string{"cli"},
		WorkflowState: "triage", Turn: "agent",
		WorkflowMeta: &work.WorkflowState{Name: "triage", Label: "triage", Turn: "agent"},
	}}
	index := ticketIndex(tickets)
	if len(index) != 1 {
		t.Fatalf("index has %d records, want 1", len(index))
	}
	if index[0].Body != "" {
		t.Errorf("the listing still carries a body: %q", index[0].Body)
	}
	// perf: every field of the workflow node is already stated on the line, so
	// carrying it costs 22KB of restatement across a 333-ticket listing.
	if index[0].WorkflowMeta != nil {
		t.Errorf("the listing still carries the workflow node: %+v", index[0].WorkflowMeta)
	}
	if index[0].WorkflowState != "triage" || index[0].Turn != "agent" {
		t.Errorf("dropping the node took the fields that restated it: %+v", index[0])
	}
	got := index[0]
	got.Body = tickets[0].Body
	got.WorkflowMeta = tickets[0].WorkflowMeta
	if !reflect.DeepEqual(got, tickets[0]) {
		t.Errorf("the index changed a field it was not meant to:\n got %+v\nwant %+v", got, tickets[0])
	}
	// safety: the source slice must be untouched, so a caller rendering pretty
	// output from the same tickets still has their bodies.
	if tickets[0].Body == "" || tickets[0].WorkflowMeta == nil {
		t.Error("projecting the listing emptied the caller's own tickets")
	}
}
