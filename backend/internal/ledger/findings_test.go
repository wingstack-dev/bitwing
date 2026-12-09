package ledger

import (
	"context"
	"reflect"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func addFinding(t *testing.T, l *Local, m work.ManualFinding) work.Finding {
	t.Helper()
	res, err := l.AddFinding(context.Background(), AddFindingRequest{Finding: m})
	if err != nil {
		t.Fatal(err)
	}
	return res.Finding
}

func recordCheckRun(t *testing.T, l *Local, report work.RunReport) work.RecordResult {
	t.Helper()
	res, err := l.RecordCheckRun(context.Background(), RecordCheckRunRequest{Report: report})
	if err != nil {
		t.Fatal(err)
	}
	return res.Result
}

// sustainFinding reports one breach until it has earned a ticket, and answers
// with the finding the runs walked to the threshold.
func sustainFinding(t *testing.T, l *Local, source, fingerprint string, runs int) work.Finding {
	t.Helper()
	for range runs {
		recordCheckRun(t, l, work.RunReport{Source: source, Findings: []work.FindingInput{
			{Fingerprint: fingerprint, Severity: work.SeverityHigh, Title: "a persistent breach", Detail: "still here"},
		}})
	}
	res, err := l.ListFindings(context.Background(), ListFindingsRequest{Filter: work.FindingFilter{Source: source}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Findings) != 1 {
		t.Fatalf("source %s holds %d findings, want 1", source, len(res.Findings))
	}
	return res.Findings[0]
}

// promotedWireTicket drops the store id work.Ticket keeps off the wire, so a
// locally read ticket compares against one that crossed HTTP.
func promotedWireTicket(t work.Ticket) work.Ticket {
	t.ID = 0
	return t
}

func TestAddFindingRecordsTheObservationAsEntered(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	ticket, err := local.Store().CreateTicket(ctx, work.Ticket{Title: "Context", Body: "## Summary\nA ticket.\n"})
	if err != nil {
		t.Fatal(err)
	}

	fnd := addFinding(t, local, work.ManualFinding{
		Kind:     "docs-drift",
		Message:  "the serve page names the old port\nit has said 8080 since the move",
		Severity: work.SeverityHigh,
		Source:   "parity-gate",
		Repo:     "bitwing",
		Ticket:   ticket.Key,
		Actor:    "fixture-agent",
		Labels:   []string{"Docs", "triage"},
	})

	if fnd.Kind != "docs-drift" || fnd.Severity != work.SeverityHigh || fnd.Source != "parity-gate" ||
		fnd.Repo != "bitwing" || fnd.LinkedTicket != ticket.Key || fnd.Actor != "fixture-agent" ||
		fnd.Status != work.FindingOpen {
		t.Fatalf("finding lost a field it was given: %+v", fnd)
	}
	if fnd.Title != "the serve page names the old port" || fnd.Detail != "it has said 8080 since the move" {
		t.Fatalf("message did not split into title and detail: %+v", fnd)
	}
	if !reflect.DeepEqual(fnd.Labels, []string{"docs", "triage"}) {
		t.Fatalf("labels %v, want them normalized", fnd.Labels)
	}
}

func TestAddFindingRefreshesTheRowWhenTheObservationRepeats(t *testing.T) {
	local := openLocal(t)
	observation := work.ManualFinding{Kind: "friction", Message: "the cache is never mentioned"}

	first := addFinding(t, local, observation)
	second := addFinding(t, local, observation)

	if second.ID != first.ID || second.Fingerprint != first.Fingerprint {
		t.Fatalf("repeat opened a second row: %+v then %+v", first, second)
	}
	if second.Breaches <= first.Breaches {
		t.Fatalf("repeat did not count a breach: %d then %d", first.Breaches, second.Breaches)
	}
}

func TestAddFindingRejectsAnObservationTheLedgerCannotHold(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	for name, observation := range map[string]work.ManualFinding{
		"no kind":         {Message: "something"},
		"reserved kind":   {Kind: work.FindingKindCheck, Message: "something"},
		"no message":      {Kind: "friction"},
		"bad severity":    {Kind: "friction", Message: "something", Severity: "urgent"},
		"reserved source": {Kind: "friction", Message: "something", Source: "harness:security"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := local.AddFinding(ctx, AddFindingRequest{Finding: observation})
			if KindOf(err) != KindInvalid {
				t.Fatalf("got %v (%s), want invalid", err, KindOf(err))
			}
		})
	}
	t.Run("unknown ticket", func(t *testing.T) {
		_, err := local.AddFinding(ctx, AddFindingRequest{
			Finding: work.ManualFinding{Kind: "friction", Message: "something", Ticket: "BW-424242"},
		})
		if KindOf(err) != KindTicketNotFound {
			t.Fatalf("got %v (%s), want the ticket-not-found kind", err, KindOf(err))
		}
	})
}

func TestListFindingsStopsAtTheLimitAndSaysWhenItCut(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	for _, message := range []string{"first", "second", "third"} {
		addFinding(t, local, work.ManualFinding{Kind: "friction", Message: message})
	}

	for _, tc := range []struct {
		limit, want int
		truncated   bool
	}{
		{limit: 0, want: 3},
		{limit: 2, want: 2, truncated: true},
		{limit: 3, want: 3},
		{limit: 9, want: 3},
	} {
		res, err := local.ListFindings(ctx, ListFindingsRequest{Filter: work.FindingFilter{Limit: tc.limit}})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Findings) != tc.want || res.Truncated != tc.truncated {
			t.Errorf("limit %d returned %d findings truncated=%v, want %d truncated=%v",
				tc.limit, len(res.Findings), res.Truncated, tc.want, tc.truncated)
		}
	}
}

func TestListFindingsNarrowsOnTheFilterItIsGiven(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	addFinding(t, local, work.ManualFinding{Kind: "friction", Message: "slow step", Repo: "bitwing", Labels: []string{"tooling"}})
	addFinding(t, local, work.ManualFinding{Kind: "security", Message: "a secret in a fixture", Repo: "sample-guide", Severity: work.SeverityCritical})

	res, err := local.ListFindings(ctx, ListFindingsRequest{Filter: work.FindingFilter{Kind: "security"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Findings) != 1 || res.Findings[0].Repo != "sample-guide" {
		t.Fatalf("kind filter returned %+v", res.Findings)
	}
}

func TestShowFindingReportsAnUnknownIDAsNotFound(t *testing.T) {
	local := openLocal(t)
	_, err := local.ShowFinding(context.Background(), ShowFindingRequest{ID: 424242})
	if KindOf(err) != KindNotFound {
		t.Fatalf("got %v (%s), want not found", err, KindOf(err))
	}
}

func TestShowFindingCarriesTheLabelsTheListingShows(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	added := addFinding(t, local, work.ManualFinding{Kind: "friction", Message: "slow step", Labels: []string{"tooling"}})

	res, err := local.ShowFinding(ctx, ShowFindingRequest{ID: added.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Finding, added) {
		t.Fatalf("show answered %+v, add answered %+v", res.Finding, added)
	}
}

func TestRecordCheckRunUpsertsWhatItReportsAndResolvesWhatItDoesNot(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)

	first := recordCheckRun(t, local, work.RunReport{Source: "security-review", Findings: []work.FindingInput{
		{Fingerprint: "sec:1", Severity: work.SeverityHigh, Title: "a token in a fixture", Detail: "line 12"},
		{Fingerprint: "sec:2", Severity: work.SeverityLow, Title: "a weak hash", Detail: "line 40"},
	}})
	if first.Outcome != work.CheckFailed || first.Seen != 2 || first.New != 2 {
		t.Fatalf("first run %+v", first)
	}

	second := recordCheckRun(t, local, work.RunReport{Source: "security-review", Findings: []work.FindingInput{
		{Fingerprint: "sec:1", Severity: work.SeverityHigh, Title: "a token in a fixture", Detail: "line 12"},
	}})
	if second.Updated != 1 || second.Resolved != 1 {
		t.Fatalf("second run %+v", second)
	}

	res, err := local.ListFindings(ctx, ListFindingsRequest{Filter: work.FindingFilter{Source: "security-review", All: true}})
	if err != nil {
		t.Fatal(err)
	}
	statuses := map[string]string{}
	for _, f := range res.Findings {
		statuses[f.Fingerprint] = f.Status
	}
	if statuses["sec:1"] != work.FindingOpen || statuses["sec:2"] != work.FindingResolved {
		t.Fatalf("statuses %v", statuses)
	}
}

func TestRecordCheckRunResolvesNothingWhenTheCheckCouldNotRun(t *testing.T) {
	local := openLocal(t)
	recordCheckRun(t, local, work.RunReport{Source: "security-review", Findings: []work.FindingInput{
		{Fingerprint: "sec:1", Severity: work.SeverityHigh, Title: "a token in a fixture"},
	}})

	blind := recordCheckRun(t, local, work.RunReport{
		Source: "security-review", Outcome: work.CheckCouldNotRun, Reason: "the scanner binary is missing",
	})
	if blind.Outcome != work.CheckCouldNotRun || blind.Resolved != 0 {
		t.Fatalf("blind run %+v", blind)
	}
}

func TestRecordCheckRunRefusesAReportThatContradictsItself(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	for name, report := range map[string]work.RunReport{
		"no source":            {Findings: []work.FindingInput{{Fingerprint: "a", Title: "t"}}},
		"blind without reason": {Source: "audit", Outcome: work.CheckCouldNotRun},
		"blind with findings": {
			Source: "audit", Outcome: work.CheckCouldNotRun, Reason: "no harness",
			Findings: []work.FindingInput{{Fingerprint: "a", Title: "t"}},
		},
		"passed with findings": {
			Source: "audit", Outcome: work.CheckPassed,
			Findings: []work.FindingInput{{Fingerprint: "a", Title: "t"}},
		},
		"no fingerprint": {Source: "audit", Findings: []work.FindingInput{{Title: "t"}}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := local.RecordCheckRun(ctx, RecordCheckRunRequest{Report: report})
			if KindOf(err) != KindInvalid {
				t.Fatalf("got %v (%s), want invalid", err, KindOf(err))
			}
		})
	}
}

func TestListCheckSourcesReportsEveryCheckThatHasRun(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	recordCheckRun(t, local, work.RunReport{Source: "security-review", Findings: []work.FindingInput{
		{Fingerprint: "sec:1", Severity: work.SeverityHigh, Title: "a token in a fixture"},
	}})
	recordCheckRun(t, local, work.RunReport{Source: "docs-audit", Outcome: work.CheckCouldNotRun, Reason: "the site would not build"})

	res, err := local.ListCheckSources(ctx, ListCheckSourcesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]work.CheckSource{}
	for _, c := range res.Sources {
		byName[c.Source] = c
	}
	if got := byName["security-review"]; got.Outcome != work.CheckFailed || got.OpenIssues != 1 || got.Runs != 1 {
		t.Fatalf("security-review %+v", got)
	}
	if got := byName["docs-audit"]; got.Outcome != work.CheckCouldNotRun || got.BlindRuns != 1 || got.Reason == "" {
		t.Fatalf("docs-audit %+v", got)
	}
}

func TestListCheckSourcesIsEmptyBeforeAnyRun(t *testing.T) {
	res, err := openLocal(t).ListCheckSources(context.Background(), ListCheckSourcesRequest{})
	if err != nil || len(res.Sources) != 0 {
		t.Fatalf("sources %+v err %v", res.Sources, err)
	}
}

func TestPromoteFindingRefusesASampleAndMintsATicketForASustainedBreach(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)

	sample := sustainFinding(t, local, "security-review", "sec:1", 1)
	if _, err := local.PromoteFinding(ctx, PromoteFindingRequest{ID: sample.ID}); KindOf(err) != KindConflict {
		t.Fatalf("promoting a sample gave %v (%s), want conflict", err, KindOf(err))
	}

	sustained := sustainFinding(t, local, "security-review", "sec:1", work.SustainRuns-1)
	res, err := local.PromoteFinding(ctx, PromoteFindingRequest{ID: sustained.ID, Priority: "P0", Repo: "bitwing"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Finding.Status != work.FindingPromoted || res.Finding.TicketKey != res.Ticket.Key {
		t.Fatalf("promotion did not link both ways: %+v %+v", res.Finding, res.Ticket)
	}
	if res.Ticket.Title != sustained.Title || res.Ticket.Priority != "P0" || res.Ticket.Repo != "bitwing" {
		t.Fatalf("ticket %+v", res.Ticket)
	}
}

func TestPromoteFindingFilesASampleWhenForced(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	sample := addFinding(t, local, work.ManualFinding{Kind: "friction", Message: "a slow step", Severity: work.SeverityLow})

	res, err := local.PromoteFinding(ctx, PromoteFindingRequest{ID: sample.ID, Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Ticket.Priority != work.PriorityForSeverity(work.SeverityLow) {
		t.Fatalf("priority %q did not default from the severity", res.Ticket.Priority)
	}
}

func TestPromoteFindingSeparatesAMissingFindingFromAnUnpromotableOne(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	promoted := addFinding(t, local, work.ManualFinding{Kind: "friction", Message: "a slow step"})
	if _, err := local.PromoteFinding(ctx, PromoteFindingRequest{ID: promoted.ID, Force: true}); err != nil {
		t.Fatal(err)
	}

	if _, err := local.PromoteFinding(ctx, PromoteFindingRequest{ID: 424242, Force: true}); KindOf(err) != KindNotFound {
		t.Fatalf("missing finding gave %v (%s), want not found", err, KindOf(err))
	}
	if _, err := local.PromoteFinding(ctx, PromoteFindingRequest{ID: promoted.ID, Force: true}); KindOf(err) != KindConflict {
		t.Fatalf("second promotion gave %v (%s), want conflict", err, KindOf(err))
	}
}

func TestDismissFindingMarksItWontFixWithItsReason(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	fnd := addFinding(t, local, work.ManualFinding{Kind: "security", Message: "a secret in a fixture"})

	res, err := local.DismissFinding(ctx, DismissFindingRequest{ID: fnd.ID, Reason: "test fixture, not a real secret"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Finding.Status != work.FindingWontFix || res.Finding.DismissReason != "test fixture, not a real secret" {
		t.Fatalf("dismissed finding %+v", res.Finding)
	}
}

func TestDismissFindingRefusesAnEmptyReasonAMissingIDAndARepeat(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	fnd := addFinding(t, local, work.ManualFinding{Kind: "security", Message: "a secret in a fixture"})

	if _, err := local.DismissFinding(ctx, DismissFindingRequest{ID: fnd.ID, Reason: "  "}); KindOf(err) != KindInvalid {
		t.Fatalf("empty reason gave %v (%s), want invalid", err, KindOf(err))
	}
	if _, err := local.DismissFinding(ctx, DismissFindingRequest{ID: 424242, Reason: "gone"}); KindOf(err) != KindNotFound {
		t.Fatalf("missing finding gave %v (%s), want not found", err, KindOf(err))
	}
	if _, err := local.DismissFinding(ctx, DismissFindingRequest{ID: fnd.ID, Reason: "a reason"}); err != nil {
		t.Fatal(err)
	}
	if _, err := local.DismissFinding(ctx, DismissFindingRequest{ID: fnd.ID, Reason: "again"}); KindOf(err) != KindConflict {
		t.Fatalf("second dismissal gave %v (%s), want conflict", err, KindOf(err))
	}
}

// work.FindingFilter and work.ManualFinding carry no JSON tags of their own, so
// the round trips below are what pin their fields to the wire.
func TestListFindingsAnswersTheSameOverHTTPAsLocally(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	for _, message := range []string{"first", "second", "third"} {
		addFinding(t, local, work.ManualFinding{Kind: "friction", Message: message, Repo: "bitwing", Labels: []string{"tooling"}})
	}
	addFinding(t, local, work.ManualFinding{Kind: "security", Message: "a secret", Repo: "sample-guide"})
	client := clientFor(t, local, ServerOptions{}, "test")

	filter := work.FindingFilter{Kind: "friction", Repo: "bitwing", Label: "tooling", Status: work.FindingOpen, Limit: 2}
	want, err := local.ListFindings(ctx, ListFindingsRequest{Filter: filter})
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.ListFindings(ctx, ListFindingsRequest{Filter: filter})
	if err != nil {
		t.Fatal(err)
	}
	if !want.Truncated || !reflect.DeepEqual(got, want) {
		t.Fatalf("client answered %+v, local %+v", got, want)
	}
}

func TestAddFindingCrossesTheWireWithEveryFieldItWasGiven(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	ticket, err := local.Store().CreateTicket(ctx, work.Ticket{Title: "Context", Body: "## Summary\nA ticket.\n"})
	if err != nil {
		t.Fatal(err)
	}
	client := clientFor(t, local, ServerOptions{}, "test")

	added, err := client.AddFinding(ctx, AddFindingRequest{Finding: work.ManualFinding{
		Kind:     "docs-drift",
		Message:  "the serve page names the old port\nit has said 8080 since the move",
		Severity: work.SeverityHigh,
		Source:   "parity-gate",
		Repo:     "bitwing",
		Ticket:   ticket.Key,
		Actor:    "fixture-agent",
		Labels:   []string{"docs"},
	}})
	if err != nil {
		t.Fatal(err)
	}

	shown, err := local.ShowFinding(ctx, ShowFindingRequest{ID: added.Finding.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(added.Finding, shown.Finding) {
		t.Fatalf("client answered %+v, the stored row is %+v", added.Finding, shown.Finding)
	}
	if shown.Finding.Severity != work.SeverityHigh || shown.Finding.Source != "parity-gate" ||
		shown.Finding.Repo != "bitwing" || shown.Finding.LinkedTicket != ticket.Key ||
		shown.Finding.Actor != "fixture-agent" || shown.Finding.Detail == "" {
		t.Fatalf("a request field did not cross: %+v", shown.Finding)
	}
}

func TestRecordCheckRunCrossesTheWireWithWhatTheRunReported(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	client := clientFor(t, local, ServerOptions{}, "test")

	recorded, err := client.RecordCheckRun(ctx, RecordCheckRunRequest{Report: work.RunReport{
		Source: "security-review",
		Findings: []work.FindingInput{
			{Fingerprint: "sec:1", Severity: work.SeverityCritical, Title: "a token in a fixture", Detail: "line 12"},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if recorded.Result != (work.RecordResult{Source: "security-review", Outcome: work.CheckFailed, Seen: 1, New: 1}) {
		t.Fatalf("result %+v", recorded.Result)
	}

	res, err := local.ListFindings(ctx, ListFindingsRequest{Filter: work.FindingFilter{Source: "security-review"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Findings) != 1 {
		t.Fatalf("stored findings %+v", res.Findings)
	}
	if stored := res.Findings[0]; stored.Fingerprint != "sec:1" || stored.Severity != work.SeverityCritical ||
		stored.Title != "a token in a fixture" || stored.Detail != "line 12" {
		t.Fatalf("a reported field did not cross: %+v", res.Findings[0])
	}
}

func TestPromoteFindingCarriesBothPayloadsOverHTTP(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	client := clientFor(t, local, ServerOptions{}, "test")
	fnd := addFinding(t, local, work.ManualFinding{Kind: "friction", Message: "a slow step", Repo: "bitwing"})

	got, err := client.PromoteFinding(ctx, PromoteFindingRequest{ID: fnd.ID, Force: true})
	if err != nil {
		t.Fatal(err)
	}

	shown, err := local.ShowFinding(ctx, ShowFindingRequest{ID: fnd.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Finding, shown.Finding) {
		t.Fatalf("client finding %+v, local %+v", got.Finding, shown.Finding)
	}
	id, err := work.ParseTicketKey(got.Ticket.Key)
	if err != nil {
		t.Fatal(err)
	}
	minted, err := local.Store().GetTicket(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Ticket, promotedWireTicket(minted)) {
		t.Fatalf("client ticket %+v, local %+v", got.Ticket, minted)
	}
}

func TestListCheckSourcesAnswersTheSameOverHTTPAsLocally(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	recordCheckRun(t, local, work.RunReport{Source: "docs-audit", Outcome: work.CheckCouldNotRun, Reason: "the site would not build"})
	client := clientFor(t, local, ServerOptions{}, "test")

	want, err := local.ListCheckSources(ctx, ListCheckSourcesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.ListCheckSources(ctx, ListCheckSourcesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("client answered %+v, local %+v", got, want)
	}
}

func TestDismissFindingReportsTheSameKindOverHTTPAsLocally(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	client := clientFor(t, local, ServerOptions{}, "test")

	_, localErr := local.DismissFinding(ctx, DismissFindingRequest{ID: 424242, Reason: "gone"})
	_, remoteErr := client.DismissFinding(ctx, DismissFindingRequest{ID: 424242, Reason: "gone"})
	if KindOf(remoteErr) != KindNotFound || remoteErr.Error() != localErr.Error() {
		t.Fatalf("remote %v (%s), local %v (%s)", remoteErr, KindOf(remoteErr), localErr, KindOf(localErr))
	}
}
