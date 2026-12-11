package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/env"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func commitInRepo(t *testing.T, dir, message string) string {
	t.Helper()
	git := func(args ...string) string {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = dir
		c.Env = env.CleanGitEnviron("GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	f := filepath.Join(dir, "change.txt")
	old, _ := os.ReadFile(f)
	if err := os.WriteFile(f, append(old, []byte(message+"\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "change.txt")
	git("commit", "-q", "-m", message)
	return git("rev-parse", "HEAD")
}

func decodeLandingResults(t *testing.T, out string) []work.LandingResult {
	t.Helper()
	var results []work.LandingResult
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		var r work.LandingResult
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("decode %q: %v", line, err)
		}
		results = append(results, r)
	}
	return results
}

func TestRecordLandingsRecordsNamedTicketsOnceAndMovesTriageToInFlight(t *testing.T) {
	useTempWorkDB(t)
	ctx := context.Background()
	s := openTestDBStore(t)
	triage, _ := s.CreateTicket(ctx, work.Ticket{Title: "landed in a subject"})
	trailer, _ := s.CreateTicket(ctx, work.Ticket{Title: "landed in a trailer"})
	done, _ := s.CreateTicket(ctx, work.Ticket{Title: "already done"})
	mentioned, _ := s.CreateTicket(ctx, work.Ticket{Title: "only mentioned in prose"})
	doneStatus := work.StatusDone
	if _, err := s.UpdateTicket(ctx, done.ID, work.TicketUpdate{Status: &doneStatus}, "test"); err != nil {
		t.Fatal(err)
	}

	repo := initGitRepoOnBranch(t, "main")
	first := commitInRepo(t, repo, "fix: tighten the parser ("+triage.Key+")")
	second := commitInRepo(t, repo, "feat: add a flag\n\nWhy: the review of "+mentioned.Key+" asked for it.\n\nTickets: "+trailer.Key+", "+done.Key)
	commitInRepo(t, repo, "chore: no ticket")

	out := mustRunCLI(t, ticketCmd(), "record-landings", "--repo", repo, "--ref", "main", "-o", "json")
	results := decodeLandingResults(t, out)
	want := []work.LandingResult{
		{Ticket: triage.Key, Commit: first, Outcome: work.LandingRecorded, MovedTo: work.StatusInFlight},
		{Ticket: trailer.Key, Commit: second, Outcome: work.LandingRecorded, MovedTo: work.StatusInFlight},
		{Ticket: done.Key, Commit: second, Outcome: work.LandingSkipped, Reason: "ticket is done"},
	}
	if len(results) != len(want) {
		t.Fatalf("results = %+v, want %d records", results, len(want))
	}
	for i, w := range want {
		r := results[i]
		if r.Ticket != w.Ticket || r.Commit != w.Commit || r.Outcome != w.Outcome || r.MovedTo != w.MovedTo || r.Reason != w.Reason {
			t.Errorf("result %d = %+v, want %+v", i, r, w)
		}
		if r.Repository != filepath.Base(repo) {
			t.Errorf("result %d repository = %q, want %q", i, r.Repository, filepath.Base(repo))
		}
	}
	evidence, err := s.ListWorkflowEvidence(ctx, triage.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(evidence) != 1 || evidence[0].Kind != work.EvidenceLandedCommit || evidence[0].Revision != first {
		t.Fatalf("evidence on %s = %+v, want the landed commit %s", triage.Key, evidence, first)
	}
	if got, _ := s.GetTicket(ctx, mentioned.ID); got.Status != work.StatusTriage {
		t.Errorf("%s mentioned only in a body moved to %s", mentioned.Key, got.Status)
	}

	if again := mustRunCLI(t, ticketCmd(), "record-landings", "--repo", repo, "--ref", "main", "-o", "json"); strings.TrimSpace(again) != "" {
		t.Errorf("second run = %q, want nothing new from the remembered position", again)
	}

	third := commitInRepo(t, repo, "fix: follow-up ("+triage.Key+")")
	reread := decodeLandingResults(t, mustRunCLI(t, ticketCmd(), "record-landings", "--repo", repo, "--ref", "main", "--since", "main~4", "-o", "json"))
	var outcomes []string
	for _, r := range reread {
		outcomes = append(outcomes, r.Ticket+"@"+r.Commit[:7]+"="+r.Outcome)
	}
	wantOutcomes := []string{
		triage.Key + "@" + first[:7] + "=" + work.LandingAlreadyRecorded,
		trailer.Key + "@" + second[:7] + "=" + work.LandingAlreadyRecorded,
		done.Key + "@" + second[:7] + "=" + work.LandingSkipped,
		triage.Key + "@" + third[:7] + "=" + work.LandingRecorded,
	}
	if strings.Join(outcomes, " ") != strings.Join(wantOutcomes, " ") {
		t.Errorf("re-read from --since = %v, want %v", outcomes, wantOutcomes)
	}
	if evidence, _ := s.ListWorkflowEvidence(ctx, triage.ID); len(evidence) != 2 {
		t.Errorf("evidence on %s after re-read = %d records, want 2", triage.Key, len(evidence))
	}
}

func TestRecordLandingsRefusesAnUnknownRef(t *testing.T) {
	useTempWorkDB(t)
	repo := initGitRepoOnBranch(t, "main")
	_, err := runCLI(t, ticketCmd(), "record-landings", "--repo", repo, "--ref", "origin/nope")
	if err == nil || !strings.Contains(err.Error(), "origin/nope") {
		t.Fatalf("err = %v, want a refusal naming the ref", err)
	}
}

func seedShortCloseTicket(t *testing.T, priority string) (*work.Store, work.Ticket) {
	t.Helper()
	ctx := context.Background()
	s := openTestDBStore(t)
	ticket, err := s.CreateTicket(ctx, work.Ticket{Title: "small fix", Priority: priority, Repo: "weavewing"})
	if err != nil {
		t.Fatal(err)
	}
	return s, ticket
}

func recordLandedCommit(t *testing.T, ticket work.Ticket) {
	t.Helper()
	repo := initGitRepoOnBranch(t, "main")
	commitInRepo(t, repo, "fix: small ("+ticket.Key+")")
	mustRunCLI(t, ticketCmd(), "record-landings", "--repo", repo, "--ref", "main", "-o", "json")
}

func TestShortCloseClosesALowStakesTicketWithLandedEvidence(t *testing.T) {
	useTempWorkDB(t)
	ctx := context.Background()
	s, ticket := seedShortCloseTicket(t, "P3")
	recordLandedCommit(t, ticket)

	mustRunCLI(t, ticketStatusCmd(), "-i", ticket.Key, "-s", "done", "--summary", "Fixed the typo in the help.", "-o", "plain")

	got, err := s.GetTicket(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != work.StatusDone {
		t.Fatalf("status = %q, want done", got.Status)
	}
	report, ok, err := s.LatestReport(ctx, ticket.ID)
	if err != nil || !ok {
		t.Fatalf("closing report stored = %v, %v", ok, err)
	}
	if report.Sections[work.SecSummary] != "Fixed the typo in the help." {
		t.Errorf("summary = %q", report.Sections[work.SecSummary])
	}
	if !strings.Contains(report.Sections[work.SecDone], work.EvidenceLandedCommit) {
		t.Errorf("done section = %q, want it to cite the landed commit", report.Sections[work.SecDone])
	}
}

func TestShortCloseRefusesWithoutChangingTheTicket(t *testing.T) {
	cases := []struct {
		name     string
		priority string
		evidence bool
		profile  bool
		summary  string
		want     string
	}{
		{name: "no evidence", priority: "P3", want: "no recorded evidence"},
		{name: "P1 ticket", priority: "P1", evidence: true, want: "P1"},
		{name: "P0 ticket", priority: "P0", evidence: true, want: "P0"},
		{name: "required stage owed", priority: "P2", evidence: true, profile: true, want: "required delivery stages"},
		{name: "more than one line", priority: "P3", evidence: true, summary: "Fixed it.\nAnd more.", want: "one line"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			useTempWorkDB(t)
			ctx := context.Background()
			s, ticket := seedShortCloseTicket(t, tc.priority)
			if tc.profile {
				if _, err := s.PutDeliveryProfile(ctx, work.DeliveryProfileDefinition{
					Key:      "demo",
					Selector: work.DeliveryProfileSelector{Repository: "weavewing"},
					Stages:   []work.DeliveryStageDefinition{{Key: work.StageDeliveryDecision, Required: true, EvidenceKinds: []string{"delivery-decision"}}},
				}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.evidence {
				recordLandedCommit(t, ticket)
			}
			before, _ := s.GetTicket(ctx, ticket.ID)
			summary := tc.summary
			if summary == "" {
				summary = "Fixed it."
			}
			_, err := runCLI(t, ticketStatusCmd(), "-i", ticket.Key, "-s", "done", "--summary", summary)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want a refusal containing %q", err, tc.want)
			}
			after, _ := s.GetTicket(ctx, ticket.ID)
			if after.Status != before.Status {
				t.Errorf("status moved %s -> %s on a refused short close", before.Status, after.Status)
			}
			if _, ok, _ := s.LatestReport(ctx, ticket.ID); ok {
				t.Error("a refused short close stored a closing report")
			}
		})
	}
}

func TestShortCloseSummaryIsOnlyForDone(t *testing.T) {
	useTempWorkDB(t)
	_, ticket := seedShortCloseTicket(t, "P3")
	_, err := runCLI(t, ticketStatusCmd(), "-i", ticket.Key, "-s", "in_flight", "--summary", "Fixed it.")
	if err == nil || !strings.Contains(err.Error(), "only applies to -s done") {
		t.Fatalf("err = %v, want a refusal naming -s done", err)
	}
	_, err = runCLI(t, ticketStatusCmd(), "-i", ticket.Key, "-s", "done", "--summary", "Fixed it.", "--report", closingReport)
	if err == nil || !strings.Contains(err.Error(), "not both") {
		t.Fatalf("err = %v, want a refusal of both closes at once", err)
	}
}

func TestRecordLandingsReadsTheWholeBranchWhenTheRememberedCommitIsMissing(t *testing.T) {
	useTempWorkDB(t)
	ctx := context.Background()
	s := openTestDBStore(t)
	ticket, _ := s.CreateTicket(ctx, work.Ticket{Title: "landed in a second clone"})

	first := filepath.Join(t.TempDir(), "same")
	second := filepath.Join(t.TempDir(), "same")
	for _, dir := range []string{first, second} {
		if err := os.Rename(initGitRepoOnBranch(t, "main"), dir); err != nil {
			t.Fatal(err)
		}
	}
	commitInRepo(t, first, "chore: unrelated")
	mustRunCLI(t, ticketCmd(), "record-landings", "--repo", first, "--ref", "main", "-o", "json")
	landed := commitInRepo(t, second, "fix: landed ("+ticket.Key+")")

	results := decodeLandingResults(t, mustRunCLI(t, ticketCmd(), "record-landings", "--repo", second, "--ref", "main", "-o", "json"))
	if len(results) != 1 || results[0].Commit != landed || results[0].Outcome != work.LandingRecorded {
		t.Fatalf("results = %+v, want %s recorded from the whole branch", results, landed)
	}
}
