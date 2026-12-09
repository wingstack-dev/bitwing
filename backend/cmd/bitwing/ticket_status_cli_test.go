package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

const closingReport = `## Summary
Closed from one file.

## Done
The sequence ran.

## Not done
none

## Follow-ups
none

## Decisions and tradeoffs
Settled only the blocking stage.

## Outbound Communications
none
`

func writeReport(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "report.md")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func seedClosableTicket(t *testing.T) (*work.Store, work.Ticket) {
	t.Helper()
	ctx := context.Background()
	s := openTestDBStore(t)
	profile := work.DeliveryProfileDefinition{
		Key:      "demo",
		Selector: work.DeliveryProfileSelector{Repository: "bitwing"},
		Stages: []work.DeliveryStageDefinition{
			{Key: work.StageDeliveryDecision, Required: true, EvidenceKinds: []string{"delivery-decision"}},
			{Key: "independent-review", EvidenceKinds: []string{"review-pass"}},
		},
	}
	if _, err := s.PutDeliveryProfile(ctx, profile); err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, work.Ticket{Title: "close me", Repo: "bitwing"})
	if err != nil {
		t.Fatal(err)
	}
	return s, ticket
}

func TestTicketStatusDoneWithAReportRunsTheWholeClosingSequence(t *testing.T) {
	useTempWorkDB(t)
	ctx := context.Background()
	s, ticket := seedClosableTicket(t)

	out := mustRunCLI(t, ticketStatusCmd(), "-i", ticket.Key, "-s", "done", "--report-file", writeReport(t, closingReport), "-o", "plain")
	if strings.TrimSpace(out) != ticket.Key {
		t.Fatalf("out = %q, want %s", out, ticket.Key)
	}

	got, err := s.GetTicket(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != work.StatusDone {
		t.Errorf("status = %q, want done", got.Status)
	}
	if _, ok, err := s.LatestReport(ctx, ticket.ID); err != nil || !ok {
		t.Errorf("closing report stored = %v, %v", ok, err)
	}
	contract, err := s.TicketDeliveryContract(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, ob := range contract.Obligations {
		switch ob.Stage.Key {
		case work.StageDeliveryDecision:
			if !ob.Satisfied || ob.Disposition != work.StageOutcomeSuccess {
				t.Errorf("blocking stage = %+v, want a success disposition", ob)
			}
		default:
			if ob.Satisfied {
				t.Errorf("optional stage %q was settled by a command that ran no check", ob.Stage.Key)
			}
		}
	}
}

func TestTicketStatusRejectsAnIncompleteReportBeforeWriting(t *testing.T) {
	useTempWorkDB(t)
	ctx := context.Background()
	s, ticket := seedClosableTicket(t)

	body := strings.ReplaceAll(closingReport, "## Decisions and tradeoffs\nSettled only the blocking stage.\n", "")
	if _, err := runCLI(t, ticketStatusCmd(), "-i", ticket.Key, "-s", "done", "--report-file", writeReport(t, body)); err == nil {
		t.Fatal("an incomplete report should be rejected")
	}
	got, err := s.GetTicket(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != work.StatusTriage {
		t.Errorf("status = %q, want the ticket untouched in triage", got.Status)
	}
}

func TestTicketStatusRefusesATicketAlreadyDone(t *testing.T) {
	useTempWorkDB(t)
	_, ticket := seedClosableTicket(t)
	path := writeReport(t, closingReport)

	mustRunCLI(t, ticketStatusCmd(), "-i", ticket.Key, "-s", "done", "--report-file", path, "-o", "plain")
	_, err := runCLI(t, ticketStatusCmd(), "-i", ticket.Key, "-s", "done", "--report-file", path)
	if err == nil || !strings.Contains(err.Error(), "already done") {
		t.Fatalf("second run = %v, want a refusal naming the done status", err)
	}
}

func TestTicketStatusDoneWithoutAReportNamesTheFlag(t *testing.T) {
	useTempWorkDB(t)
	_, ticket := seedClosableTicket(t)

	mustRunCLI(t, ticketStatusCmd(), "-i", ticket.Key, "-s", "in_flight", "-o", "plain")
	_, err := runCLI(t, ticketStatusCmd(), "-i", ticket.Key, "-s", "done")
	if err == nil || !strings.Contains(err.Error(), "--report-file") {
		t.Fatalf("blocked close = %v, want a refusal naming --report-file", err)
	}
}

func TestTicketStatusRejectsAReportOnAnyOtherStatus(t *testing.T) {
	useTempWorkDB(t)
	_, ticket := seedClosableTicket(t)

	_, err := runCLI(t, ticketStatusCmd(), "-i", ticket.Key, "-s", "in_flight",
		"--report-file", writeReport(t, closingReport))
	if err == nil || !strings.Contains(err.Error(), "-s done") {
		t.Fatalf("report on a non-done move = %v, want a usage error", err)
	}
}
