package work

import (
	"context"
	"strings"
	"testing"
)

func breach(t *testing.T, s *Store, source, fp string) RecordResult {
	t.Helper()
	res, err := s.RecordRun(context.Background(), RunReport{
		Source:   source,
		Findings: []FindingInput{{Fingerprint: fp, Title: "over budget", Severity: "high"}},
	})
	if err != nil {
		t.Fatalf("breach run: %v", err)
	}
	return res
}

func cleanRun(t *testing.T, s *Store, source string) RecordResult {
	t.Helper()
	res, err := s.RecordRun(context.Background(), RunReport{Source: source})
	if err != nil {
		t.Fatalf("clean run: %v", err)
	}
	return res
}

func blindRun(t *testing.T, s *Store, source, why string) RecordResult {
	t.Helper()
	res, err := s.RecordRun(context.Background(), RunReport{
		Source: source, Outcome: CheckCouldNotRun, Reason: why,
	})
	if err != nil {
		t.Fatalf("blind run: %v", err)
	}
	return res
}

func findingByFingerprint(t *testing.T, s *Store, fp string) Finding {
	t.Helper()
	for _, f := range listAll(t, s) {
		if f.Fingerprint == fp {
			return f
		}
	}
	t.Fatalf("no finding fingerprinted %q", fp)
	return Finding{}
}

func TestASingleBreachDoesNotEarnATicket(t *testing.T) {
	s := openTestStore(t)
	breach(t, s, "ui-perf", "lcp:/search")

	f := findingByFingerprint(t, s, "lcp:/search")
	if f.Promotable() {
		t.Errorf("one sample is promotable: streak %d, breaches %d", f.Streak, f.Breaches)
	}
	_, _, err := s.PromoteFindingToTicket(context.Background(), f.ID, "", "", false)
	if err == nil {
		t.Fatal("expected the promotion gate to refuse a single sample")
	}
	for _, want := range []string{"sustain 1/3", "budget 1/10", "--force"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q missing %q", err, want)
		}
	}
}

func TestOneRunReportingAFingerprintTwiceCountsAsOneRun(t *testing.T) {
	s := openTestStore(t)
	sample := FindingInput{Fingerprint: "lcp:/search", Title: "over budget", Severity: "high"}
	res, err := s.RecordRun(context.Background(), RunReport{
		Source:   "ui-perf",
		Findings: []FindingInput{sample, sample, sample},
	})
	if err != nil {
		t.Fatalf("record run: %v", err)
	}
	if res.Seen != 1 || res.New != 1 || res.Updated != 0 {
		t.Errorf("result = %+v, want Seen=1 New=1 Updated=0 for one distinct finding", res)
	}

	f := findingByFingerprint(t, s, "lcp:/search")
	if f.Streak != 1 || f.Breaches != 1 {
		t.Errorf("streak %d / breaches %d, want 1 / 1: one run is one run", f.Streak, f.Breaches)
	}
	if f.Promotable() {
		t.Error("a single run promoted itself by repeating one fingerprint")
	}
}

func TestARepeatedFingerprintKeepsTheLastReportOfIt(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.RecordRun(context.Background(), RunReport{
		Source: "ui-perf",
		Findings: []FindingInput{
			{Fingerprint: "lcp:/search", Title: "p50 sample", Severity: "low", Detail: "2.1s"},
			{Fingerprint: "lcp:/search", Title: "p95 sample", Severity: "high", Detail: "4.8s"},
		},
	}); err != nil {
		t.Fatalf("record run: %v", err)
	}

	f := findingByFingerprint(t, s, "lcp:/search")
	if f.Title != "p95 sample" || f.Severity != SeverityHigh || f.Detail != "4.8s" {
		t.Errorf("finding = %+v, want the last report of the fingerprint to win", f)
	}
}

func TestABreachSustainedAcrossThreeRunsEarnsExactlyOneTicket(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for range SustainRuns {
		breach(t, s, "ui-perf", "lcp:/search")
	}

	f := findingByFingerprint(t, s, "lcp:/search")
	if !f.Promotable() {
		t.Fatalf("not promotable after %d runs: %+v", SustainRuns, f)
	}
	_, tk, err := s.PromoteFindingToTicket(ctx, f.ID, "", "", false)
	if err != nil {
		t.Fatalf("promote: %v", err)
	}

	breach(t, s, "ui-perf", "lcp:/search")
	breach(t, s, "ui-perf", "lcp:/search")
	all := listAll(t, s)
	if len(all) != 1 {
		t.Fatalf("%d findings after further breaches, want 1", len(all))
	}
	if all[0].Status != FindingPromoted || all[0].TicketKey != tk.Key {
		t.Errorf("finding = %+v, want still promoted and linked to %s", all[0], tk.Key)
	}
	tickets, err := s.ListTickets(ctx, TicketFilter{})
	if err != nil {
		t.Fatalf("list tickets: %v", err)
	}
	if len(tickets) != 1 {
		t.Errorf("%d tickets, want exactly 1 from a sustained breach", len(tickets))
	}
}

func TestABreachThatRecoversLeavesNoTicketAndAnAutoResolvedFinding(t *testing.T) {
	s := openTestStore(t)
	breach(t, s, "ui-perf", "lcp:/search")
	res := cleanRun(t, s, "ui-perf")

	if res.Resolved != 1 || res.Outcome != CheckPassed {
		t.Errorf("recovery run = %+v, want 1 resolved and a passed outcome", res)
	}
	f := findingByFingerprint(t, s, "lcp:/search")
	if f.Status != FindingResolved {
		t.Errorf("status = %q, want resolved", f.Status)
	}
	if f.Streak != 0 {
		t.Errorf("streak = %d, want 0: a clean run clears the breach", f.Streak)
	}
	tickets, _ := s.ListTickets(context.Background(), TicketFilter{})
	if len(tickets) != 0 {
		t.Errorf("%d tickets from a breach that recovered, want 0", len(tickets))
	}
}

func TestACleanRunZeroesTheStreakSoAFlakeNeverSustains(t *testing.T) {
	s := openTestStore(t)
	for range 3 {
		breach(t, s, "soak", "invariant:x")
		cleanRun(t, s, "soak")
	}
	breach(t, s, "soak", "invariant:x")

	f := findingByFingerprint(t, s, "invariant:x")
	if f.Streak != 1 {
		t.Errorf("streak = %d, want 1: every clean run restarts the count", f.Streak)
	}
	if f.Promotable() {
		t.Error("an alternating flake reached the board")
	}
	if f.Breaches != 4 {
		t.Errorf("breaches = %d, want 4: the budget survives the clears", f.Breaches)
	}
}

func TestAFlappingBreachEarnsATicketWhenItBurnsItsBudget(t *testing.T) {
	s := openTestStore(t)
	for range BreachBudget {
		breach(t, s, "soak", "invariant:x")
		cleanRun(t, s, "soak")
	}
	breach(t, s, "soak", "invariant:x")

	f := findingByFingerprint(t, s, "invariant:x")
	if f.Streak >= SustainRuns {
		t.Fatalf("streak = %d: this case must be decided by the budget, not the streak", f.Streak)
	}
	if !f.Promotable() {
		t.Errorf("a breach seen %d times never earned a ticket", f.Breaches)
	}
}

func TestACheckThatCouldNotRunResolvesNothing(t *testing.T) {
	s := openTestStore(t)
	breach(t, s, "deps", "stale:sparkwing")

	res := blindRun(t, s, "deps", "proxy unreachable")
	if res.Outcome != CheckCouldNotRun {
		t.Errorf("outcome = %q, want could not run", res.Outcome)
	}
	if res.Resolved != 0 {
		t.Fatalf("resolved %d findings on a run that never looked", res.Resolved)
	}
	f := findingByFingerprint(t, s, "stale:sparkwing")
	if f.Status != FindingOpen {
		t.Errorf("status = %q, want open: a blind run is not evidence of a fix", f.Status)
	}
}

func TestACouldNotRunRunNeitherAdvancesNorBreaksAFindingStreak(t *testing.T) {
	s := openTestStore(t)
	breach(t, s, "deps", "stale:sparkwing")
	breach(t, s, "deps", "stale:sparkwing")
	blindRun(t, s, "deps", "proxy unreachable")

	f := findingByFingerprint(t, s, "stale:sparkwing")
	if f.Streak != 2 || f.Breaches != 2 {
		t.Errorf("streak %d / breaches %d, want 2 / 2: a blind run counts for neither side",
			f.Streak, f.Breaches)
	}
	breach(t, s, "deps", "stale:sparkwing")
	if f := findingByFingerprint(t, s, "stale:sparkwing"); !f.Promotable() {
		t.Errorf("streak = %d after the third real breach, want it to have sustained", f.Streak)
	}
}

func TestRepeatedInabilityToRunRaisesAFindingAgainstTheHarness(t *testing.T) {
	s := openTestStore(t)
	for i := range SustainRuns - 1 {
		blindRun(t, s, "vault-sweep", "no such file: /old/path.sh")
		if got := listAll(t, s); len(got) != 0 {
			t.Fatalf("blind run %d already filed %d findings; a retryable blip must stay quiet", i+1, len(got))
		}
	}
	blindRun(t, s, "vault-sweep", "no such file: /old/path.sh")

	f := findingByFingerprint(t, s, HarnessFingerprint("vault-sweep"))
	if f.Severity != SeverityHigh || f.Source != "vault-sweep" {
		t.Errorf("harness finding = %+v, want high severity scoped to its own check", f)
	}
	if !strings.Contains(f.Title, "could not run") {
		t.Errorf("title = %q, want it to name the outcome", f.Title)
	}
	if !strings.Contains(f.Detail, "/old/path.sh") {
		t.Errorf("detail = %q, want the reason carried through", f.Detail)
	}
	if !f.Promotable() {
		t.Errorf("harness finding not promotable at streak %d: the threshold was met before it existed", f.Streak)
	}
}

func TestTheRunThatRaisesAHarnessFindingReportsItAsSustained(t *testing.T) {
	s := openTestStore(t)
	for range SustainRuns - 1 {
		if res := blindRun(t, s, "vault-sweep", "no such file"); res.Sustained != 0 {
			t.Errorf("blind run reported %d sustained before the streak, want 0", res.Sustained)
		}
	}
	res := blindRun(t, s, "vault-sweep", "no such file")

	if res.New != 1 {
		t.Fatalf("run = %+v, want the harness finding raised", res)
	}
	if res.Sustained != 1 {
		t.Errorf("sustained = %d, want 1: the harness finding has earned a ticket on sight", res.Sustained)
	}
}

func TestOneCompletedRunClearsTheHarnessFinding(t *testing.T) {
	s := openTestStore(t)
	for range SustainRuns {
		blindRun(t, s, "vault-sweep", "no such file: /old/path.sh")
	}
	cleanRun(t, s, "vault-sweep")

	f := findingByFingerprint(t, s, HarnessFingerprint("vault-sweep"))
	if f.Status != FindingResolved {
		t.Errorf("status = %q, want resolved once the check ran again", f.Status)
	}
	for range SustainRuns {
		blindRun(t, s, "vault-sweep", "no such file: /old/path.sh")
	}
	if f := findingByFingerprint(t, s, HarnessFingerprint("vault-sweep")); f.Status != FindingOpen {
		t.Errorf("status = %q, want open again on a fresh blind streak", f.Status)
	}
}

func TestABlindCheckDoesNotDragOtherChecksDown(t *testing.T) {
	s := openTestStore(t)
	breach(t, s, "ui-perf", "lcp:/search")
	for range SustainRuns {
		blindRun(t, s, "deps", "proxy unreachable")
	}

	if f := findingByFingerprint(t, s, "lcp:/search"); f.Status != FindingOpen {
		t.Errorf("ui-perf finding = %q after another check went blind", f.Status)
	}
	for _, f := range listAll(t, s) {
		if strings.HasPrefix(f.Fingerprint, "harness:") && f.Source != "deps" {
			t.Errorf("harness finding raised against %q, want only deps", f.Source)
		}
	}
}

func TestARunThatCouldNotRunMustSayWhyAndReportNothing(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if _, err := s.RecordRun(ctx, RunReport{Source: "x", Outcome: CheckCouldNotRun}); err == nil {
		t.Error("expected a could-not-run with no reason to be refused")
	}
	_, err := s.RecordRun(ctx, RunReport{
		Source: "x", Outcome: CheckCouldNotRun, Reason: "chrome missing",
		Findings: []FindingInput{{Fingerprint: "a", Title: "A"}},
	})
	if err == nil {
		t.Error("expected a could-not-run carrying findings to be refused")
	}
	if _, err := s.RecordRun(ctx, RunReport{Source: "x", Reason: "why"}); err == nil {
		t.Error("expected a reason without a could-not-run outcome to be refused")
	}
	if _, err := s.RecordRun(ctx, RunReport{Source: "x", Outcome: "skipped"}); err == nil {
		t.Error("expected an unknown outcome to be refused")
	}
}

func TestOutcomeIsDerivedFromWhatARunReported(t *testing.T) {
	s := openTestStore(t)
	if got := cleanRun(t, s, "x").Outcome; got != CheckPassed {
		t.Errorf("outcome = %q, want passed for a run reporting nothing", got)
	}
	if got := breach(t, s, "x", "a").Outcome; got != CheckFailed {
		t.Errorf("outcome = %q, want failed for a run reporting a breach", got)
	}
	_, err := s.RecordRun(context.Background(), RunReport{
		Source: "x", Outcome: CheckPassed,
		Findings: []FindingInput{{Fingerprint: "b", Title: "B"}},
	})
	if err == nil {
		t.Error("expected a passed outcome carrying findings to be refused")
	}
}

func TestAFailedRunWithNothingToReportIsRefusedRatherThanResolvingEverything(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	breach(t, s, "soak", "invariant:x")

	_, err := s.RecordRun(ctx, RunReport{Source: "soak", Outcome: CheckFailed})
	if err == nil {
		t.Fatal("a failure with nothing to show for it was accepted")
	}
	if !strings.Contains(err.Error(), "could not run") {
		t.Errorf("error = %q, want it to point at the outcome that fits", err)
	}
	if f := findingByFingerprint(t, s, "invariant:x"); f.Status != FindingOpen {
		t.Errorf("status = %q, want the open breach untouched by a refused run", f.Status)
	}
}

func TestAReportedFingerprintCannotClaimTheHarnessNamespace(t *testing.T) {
	s := openTestStore(t)
	_, err := s.RecordRun(context.Background(), RunReport{
		Source:   "deps",
		Findings: []FindingInput{{Fingerprint: HarnessFingerprint("deps"), Title: "all fine really"}},
	})
	if err == nil {
		t.Fatal("a check forged the ledger's verdict on its own health")
	}
	if !strings.Contains(err.Error(), "reserved") {
		t.Errorf("error = %q, want it to name the reservation", err)
	}
}

func TestForcePromotesABreachThatHasNotSustained(t *testing.T) {
	s := openTestStore(t)
	breach(t, s, "security-review", "sec:key")
	f := findingByFingerprint(t, s, "sec:key")

	_, tk, err := s.PromoteFindingToTicket(context.Background(), f.ID, "", "", true)
	if err != nil {
		t.Fatalf("forced promote: %v", err)
	}
	if tk.Key == "" {
		t.Error("forced promote minted no ticket")
	}
}

func TestADismissedFindingNeverReturnsHoweverLongItBreaches(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	breach(t, s, "soak", "known:noise")
	f := findingByFingerprint(t, s, "known:noise")
	if _, err := s.DismissFinding(ctx, f.ID, "fixture, not a real breach"); err != nil {
		t.Fatalf("dismiss: %v", err)
	}
	for range BreachBudget {
		breach(t, s, "soak", "known:noise")
	}

	got := findingByFingerprint(t, s, "known:noise")
	if got.Status != FindingWontFix {
		t.Errorf("status = %q, want wont_fix however long it breaches", got.Status)
	}
	if _, _, err := s.PromoteFindingToTicket(ctx, got.ID, "", "", false); err == nil {
		t.Error("a dismissed finding was promotable")
	}
	sustained, err := s.ListFindings(ctx, FindingFilter{Sustained: true})
	if err != nil {
		t.Fatalf("list sustained: %v", err)
	}
	if len(sustained) != 0 {
		t.Errorf("dismissed finding surfaced as sustained: %+v", sustained)
	}
}

func TestSustainedFilterListsOnlyWhatHasEarnedATicket(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for range SustainRuns {
		if _, err := s.RecordRun(ctx, RunReport{Source: "audit", Findings: []FindingInput{
			{Fingerprint: "old", Title: "persistent", Severity: "high"},
		}}); err != nil {
			t.Fatalf("sustained run: %v", err)
		}
	}
	if _, err := s.RecordRun(ctx, RunReport{Source: "audit", Findings: []FindingInput{
		{Fingerprint: "old", Title: "persistent", Severity: "high"},
		{Fingerprint: "new", Title: "fresh sample", Severity: "critical"},
	}}); err != nil {
		t.Fatalf("mixed run: %v", err)
	}

	sustained, err := s.ListFindings(ctx, FindingFilter{Sustained: true})
	if err != nil {
		t.Fatalf("list sustained: %v", err)
	}
	if len(sustained) != 1 || sustained[0].Fingerprint != "old" {
		t.Errorf("sustained = %v, want only the persistent one", fingerprintsOf(sustained))
	}
	all, _ := s.ListFindings(ctx, FindingFilter{})
	if len(all) != 2 {
		t.Errorf("ledger = %v, want both findings visible", fingerprintsOf(all))
	}
}

func TestRecordReportsHowManyFindingsHaveEarnedATicket(t *testing.T) {
	s := openTestStore(t)
	for i := range SustainRuns {
		res := breach(t, s, "audit", "fp")
		want := 0
		if i == SustainRuns-1 {
			want = 1
		}
		if res.Sustained != want {
			t.Errorf("run %d reported %d sustained, want %d", i+1, res.Sustained, want)
		}
	}
}

func TestCheckSourcesReportTheLastOutcomeAndBlindStreak(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	cleanRun(t, s, "healthy")
	breach(t, s, "failing", "fp")
	blindRun(t, s, "broken", "no such file: /old/path.sh")
	blindRun(t, s, "broken", "no such file: /old/path.sh")

	sources, err := s.ListCheckSources(ctx)
	if err != nil {
		t.Fatalf("list sources: %v", err)
	}
	byName := map[string]CheckSource{}
	for _, c := range sources {
		byName[c.Source] = c
	}
	if len(byName) != 3 {
		t.Fatalf("sources = %+v, want three checks", sources)
	}
	if got := byName["healthy"]; got.Outcome != CheckPassed || got.BlindRuns != 0 || got.OpenIssues != 0 {
		t.Errorf("healthy = %+v", got)
	}
	if got := byName["failing"]; got.Outcome != CheckFailed || got.OpenIssues != 1 {
		t.Errorf("failing = %+v", got)
	}
	got := byName["broken"]
	if got.Outcome != CheckCouldNotRun || got.BlindRuns != 2 || got.Runs != 2 {
		t.Errorf("broken = %+v, want two blind runs", got)
	}
	if !strings.Contains(got.Reason, "/old/path.sh") {
		t.Errorf("reason = %q, want the cause carried", got.Reason)
	}
	cleanRun(t, s, "broken")
	sources, _ = s.ListCheckSources(ctx)
	for _, c := range sources {
		if c.Source == "broken" && (c.BlindRuns != 0 || c.Runs != 3) {
			t.Errorf("broken after recovery = %+v, want blind 0 over 3 runs", c)
		}
	}
}

func TestCheckRunsKeepEveryAttemptNewestFirst(t *testing.T) {
	s := openTestStore(t)
	blindRun(t, s, "deps", "proxy unreachable")
	breach(t, s, "deps", "stale:x")
	cleanRun(t, s, "deps")

	runs, err := s.ListCheckRuns(context.Background(), "deps", 0)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	got := []string{}
	for _, r := range runs {
		got = append(got, r.Outcome)
	}
	want := []string{CheckPassed, CheckFailed, CheckCouldNotRun}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("outcomes = %v, want %v", got, want)
	}
	if runs[1].Reported != 1 {
		t.Errorf("failed run reported %d findings, want 1", runs[1].Reported)
	}
}

// migrateFromBeforeTheHysteresis reproduces what an upgrade finds on a ledger
// an older binary wrote.
func migrateFromBeforeTheHysteresis(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	for _, col := range []string{"streak", "breaches"} {
		if _, err := s.db.ExecContext(ctx, `ALTER TABLE findings DROP COLUMN `+col); err != nil {
			t.Fatalf("drop %s: %v", col, err)
		}
	}
	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatalf("re-migrate: %v", err)
	}
}

func TestALedgerWrittenBeforeTheHysteresisKeepsItsFindings(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for _, seed := range []struct{ fingerprint, status string }{
		{"previous", FindingOpen},
		{"previous-fixed", FindingResolved},
	} {
		if _, err := s.db.ExecContext(ctx,
			`INSERT INTO findings (fingerprint, source, severity, title, detail, status, streak, breaches, first_seen, last_seen)
			 VALUES (?, 'audit', 'high', 'from an older binary', '', ?, 0, 0, ?, ?)`,
			seed.fingerprint, seed.status, now(), now()); err != nil {
			t.Fatalf("seed %s row: %v", seed.status, err)
		}
	}
	migrateFromBeforeTheHysteresis(t, s)

	f := findingByFingerprint(t, s, "previous")
	if f.Streak != 1 || f.Breaches != 1 {
		t.Errorf("back-filled to streak %d / breaches %d, want 1 / 1: it was seen once",
			f.Streak, f.Breaches)
	}
	if got := findingByFingerprint(t, s, "previous-fixed"); got.Streak != 0 {
		t.Errorf("resolved row back-filled to streak %d, want 0", got.Streak)
	}
	for range SustainRuns - 1 {
		if _, err := s.RecordRun(ctx, RunReport{Source: "audit", Findings: []FindingInput{
			{Fingerprint: "previous", Title: "from an older binary", Severity: "high"},
		}}); err != nil {
			t.Fatalf("run: %v", err)
		}
	}
	if f := findingByFingerprint(t, s, "previous"); !f.Promotable() {
		t.Errorf("previous finding = %+v, want promotable after %d total sightings", f, SustainRuns)
	}
}

func TestAResolvedFindingIsNotBackFilledWithARunThatNeverReportedIt(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO findings (fingerprint, source, severity, title, detail, status, streak, breaches, first_seen, last_seen)
		 VALUES ('previous-fixed', 'audit', 'high', 'fixed before the upgrade', '', 'resolved', 0, 0, ?, ?)`,
		now(), now()); err != nil {
		t.Fatalf("seed resolved row: %v", err)
	}
	migrateFromBeforeTheHysteresis(t, s)

	f := findingByFingerprint(t, s, "previous-fixed")
	if f.Streak != 0 {
		t.Errorf("streak = %d, want 0: a resolved finding is one a completed run did not report", f.Streak)
	}
	if f.Breaches != 1 {
		t.Errorf("breaches = %d, want 1: it was reported once before it was fixed", f.Breaches)
	}
	for range SustainRuns - 1 {
		if _, err := s.RecordRun(ctx, RunReport{Source: "audit", Findings: []FindingInput{
			{Fingerprint: "previous-fixed", Title: "back again", Severity: "high"},
		}}); err != nil {
			t.Fatalf("run: %v", err)
		}
	}
	if f := findingByFingerprint(t, s, "previous-fixed"); f.Promotable() {
		t.Errorf("regression = %+v, want it to still owe a run at streak %d", f, f.Streak)
	}
	if _, err := s.RecordRun(ctx, RunReport{Source: "audit", Findings: []FindingInput{
		{Fingerprint: "previous-fixed", Title: "back again", Severity: "high"},
	}}); err != nil {
		t.Fatalf("third breaching run: %v", err)
	}
	if f := findingByFingerprint(t, s, "previous-fixed"); !f.Promotable() {
		t.Errorf("regression = %+v, want promotable after %d breaching runs", f, SustainRuns)
	}
}

func fingerprintsOf(fs []Finding) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.Fingerprint
	}
	return out
}
