package work

import (
	"context"
	"strings"
	"testing"
)

func recordOne(t *testing.T, s *Store, source string, in FindingInput) Finding {
	t.Helper()
	if _, err := s.RecordFindings(context.Background(), source, []FindingInput{in}); err != nil {
		t.Fatalf("record %s: %v", in.Fingerprint, err)
	}
	for _, f := range listAll(t, s) {
		if f.Fingerprint == in.Fingerprint {
			return f
		}
	}
	t.Fatalf("finding %s not found after record", in.Fingerprint)
	return Finding{}
}

func sustainOne(t *testing.T, s *Store, source string, in FindingInput) Finding {
	t.Helper()
	var f Finding
	for range SustainRuns {
		f = recordOne(t, s, source, in)
	}
	return f
}

func listAll(t *testing.T, s *Store) []Finding {
	t.Helper()
	out, err := s.ListFindings(context.Background(), FindingFilter{All: true})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	return out
}

func TestRecordFindingInsertsOpen(t *testing.T) {
	s := openTestStore(t)
	res, err := s.RecordFindings(context.Background(), "security-review", []FindingInput{
		{Fingerprint: "sec:a.go:hardcoded-key", Severity: "high", Title: "hardcoded key", Detail: "line 12"},
	})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if res.New != 1 || res.Seen != 1 || res.Resolved != 0 {
		t.Errorf("result = %+v, want New=1 Seen=1 Resolved=0", res)
	}
	all := listAll(t, s)
	if len(all) != 1 {
		t.Fatalf("len = %d, want 1", len(all))
	}
	f := all[0]
	if f.Status != FindingOpen || f.Severity != SeverityHigh || f.Source != "security-review" {
		t.Errorf("finding = %+v", f)
	}
	if f.FirstSeen.IsZero() || !f.FirstSeen.Equal(f.LastSeen) {
		t.Errorf("first_seen %v / last_seen %v: want equal and nonzero", f.FirstSeen, f.LastSeen)
	}
}

func TestRecordDefaultsSeverityToMedium(t *testing.T) {
	s := openTestStore(t)
	f := recordOne(t, s, "docs", FindingInput{Fingerprint: "x", Title: "stale link"})
	if f.Severity != SeverityMedium {
		t.Errorf("severity = %q, want medium", f.Severity)
	}
}

func TestRecordRejectsBadBatchWhole(t *testing.T) {
	s := openTestStore(t)
	_, err := s.RecordFindings(context.Background(), "src", []FindingInput{
		{Fingerprint: "ok", Title: "fine", Severity: "high"},
		{Fingerprint: "bad", Title: "no severity ok", Severity: "nope"},
	})
	if err == nil {
		t.Fatal("expected error for invalid severity")
	}
	if all := listAll(t, s); len(all) != 0 {
		t.Errorf("len = %d, want 0: a rejected batch must write nothing", len(all))
	}
}

func TestRecordRequiresSourceAndFields(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if _, err := s.RecordFindings(ctx, "  ", []FindingInput{{Fingerprint: "a", Title: "t"}}); err == nil {
		t.Error("expected error for blank source")
	}
	if _, err := s.RecordFindings(ctx, "src", []FindingInput{{Fingerprint: "  ", Title: "t"}}); err == nil {
		t.Error("expected error for blank fingerprint")
	}
	if _, err := s.RecordFindings(ctx, "src", []FindingInput{{Fingerprint: "a", Title: "  "}}); err == nil {
		t.Error("expected error for blank title")
	}
}

func TestRerunRefreshesNotDuplicates(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	in := FindingInput{Fingerprint: "dup", Title: "first", Severity: "low"}
	recordOne(t, s, "src", in)
	res, err := s.RecordFindings(ctx, "src", []FindingInput{
		{Fingerprint: "dup", Title: "updated title", Severity: "high", Detail: "now worse"},
	})
	if err != nil {
		t.Fatalf("rerun: %v", err)
	}
	if res.New != 0 || res.Updated != 1 {
		t.Errorf("result = %+v, want New=0 Updated=1", res)
	}
	all := listAll(t, s)
	if len(all) != 1 {
		t.Fatalf("len = %d, want 1 (no duplicate)", len(all))
	}
	if all[0].Title != "updated title" || all[0].Severity != SeverityHigh {
		t.Errorf("finding not refreshed: %+v", all[0])
	}
}

func TestAbsentOpenFindingResolves(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if _, err := s.RecordFindings(ctx, "src", []FindingInput{
		{Fingerprint: "a", Title: "A", Severity: "high"},
		{Fingerprint: "b", Title: "B", Severity: "low"},
	}); err != nil {
		t.Fatalf("first run: %v", err)
	}
	res, err := s.RecordFindings(ctx, "src", []FindingInput{
		{Fingerprint: "a", Title: "A", Severity: "high"},
	})
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if res.Resolved != 1 {
		t.Errorf("resolved = %d, want 1", res.Resolved)
	}
	byFP := map[string]Finding{}
	for _, f := range listAll(t, s) {
		byFP[f.Fingerprint] = f
	}
	if byFP["a"].Status != FindingOpen {
		t.Errorf("a status = %q, want open", byFP["a"].Status)
	}
	if byFP["b"].Status != FindingResolved {
		t.Errorf("b status = %q, want resolved", byFP["b"].Status)
	}
}

func TestAbsentDoesNotCrossSources(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	recordOne(t, s, "src-a", FindingInput{Fingerprint: "a", Title: "A", Severity: "high"})
	if _, err := s.RecordFindings(ctx, "src-b", []FindingInput{
		{Fingerprint: "b", Title: "B", Severity: "low"},
	}); err != nil {
		t.Fatalf("src-b run: %v", err)
	}
	for _, f := range listAll(t, s) {
		if f.Fingerprint == "a" && f.Status != FindingOpen {
			t.Errorf("src-a finding wrongly changed to %q", f.Status)
		}
	}
}

func TestRecordRejectsFingerprintOwnedByAnotherCheckSource(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	first := FindingInput{Fingerprint: "shared", Title: "source A", Severity: SeverityLow}
	recordOne(t, s, "source-a", first)

	if _, err := s.RecordFindings(ctx, "source-b", []FindingInput{{
		Fingerprint: first.Fingerprint, Title: "source B", Severity: SeverityCritical,
	}}); err == nil {
		t.Fatal("second source overwrote a fingerprint owned by the first source")
	}
	all := listAll(t, s)
	if len(all) != 1 || all[0].Source != "source-a" || all[0].Title != first.Title || all[0].Severity != first.Severity {
		t.Fatalf("finding changed after cross-source collision: %+v", all)
	}
}

func TestResolvedFindingReopensAsRegression(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if _, err := s.RecordFindings(ctx, "src", []FindingInput{{Fingerprint: "r", Title: "R", Severity: "high"}}); err != nil {
		t.Fatalf("record r: %v", err)
	}
	if _, err := s.RecordFindings(ctx, "src", nil); err != nil {
		t.Fatalf("sweep omitting r, which resolves it: %v", err)
	}
	res, err := s.RecordFindings(ctx, "src", []FindingInput{{Fingerprint: "r", Title: "R", Severity: "high"}})
	if err != nil {
		t.Fatalf("record r again: %v", err)
	}
	if res.Reopened != 1 || res.New != 0 {
		t.Errorf("result = %+v, want Reopened=1 New=0", res)
	}
	if listAll(t, s)[0].Status != FindingOpen {
		t.Errorf("status = %q, want open after regression", listAll(t, s)[0].Status)
	}
}

func TestWontFixSurvivesRerun(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	f := recordOne(t, s, "src", FindingInput{Fingerprint: "w", Title: "W", Severity: "low"})
	if _, err := s.DismissFinding(ctx, f.ID, "test fixture"); err != nil {
		t.Fatalf("dismiss: %v", err)
	}
	if _, err := s.RecordFindings(ctx, "src", nil); err != nil {
		t.Fatalf("rerun omit: %v", err)
	}
	if got := mustGet(t, s, f.ID); got.Status != FindingWontFix {
		t.Errorf("status = %q, want wont_fix after omit", got.Status)
	}
	if _, err := s.RecordFindings(ctx, "src", []FindingInput{{Fingerprint: "w", Title: "W", Severity: "low"}}); err != nil {
		t.Fatalf("rerun include: %v", err)
	}
	if got := mustGet(t, s, f.ID); got.Status != FindingWontFix {
		t.Errorf("status = %q, want wont_fix after re-sight", got.Status)
	}
}

func TestPromoteFindingToTicketMintsAndLinks(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	f := sustainOne(t, s, "security-review", FindingInput{
		Fingerprint: "p", Title: "hardcoded key", Detail: "token in source", Severity: "high",
	})
	fnd, tk, err := s.PromoteFindingToTicket(ctx, f.ID, "", "", false)
	if err != nil {
		t.Fatalf("promote to ticket: %v", err)
	}
	if tk.Priority != "P1" {
		t.Errorf("ticket priority = %q, want P1 from high severity", tk.Priority)
	}
	if tk.Title != "hardcoded key" || !strings.Contains(tk.Body, "token in source") {
		t.Errorf("minted ticket = %+v, want title and detail carried over", tk)
	}
	if fnd.Status != FindingPromoted || fnd.TicketKey != tk.Key {
		t.Errorf("finding = %+v, want promoted and linked to %s", fnd, tk.Key)
	}
	g := sustainOne(t, s, "security-review", FindingInput{Fingerprint: "q", Title: "low one", Severity: "low"})
	_, tk2, err := s.PromoteFindingToTicket(ctx, g.ID, "P0", "", false)
	if err != nil {
		t.Fatalf("promote with override: %v", err)
	}
	if tk2.Priority != "P0" {
		t.Errorf("override priority = %q, want P0", tk2.Priority)
	}
	if _, _, err := s.PromoteFindingToTicket(ctx, f.ID, "", "", false); err == nil {
		t.Error("expected error promoting an already-promoted finding")
	}
}

func TestPromoteFindingToTicketRollsBackTicketWhenLinkFails(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	f := sustainOne(t, s, "security-review", FindingInput{
		Fingerprint: "rollback", Title: "must stay one fact", Severity: "high",
	})
	if _, err := s.db.ExecContext(ctx, `CREATE TRIGGER reject_finding_promotion BEFORE UPDATE OF status ON findings
		WHEN NEW.status = 'promoted' BEGIN SELECT RAISE(ABORT, 'promotion rejected'); END`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.PromoteFindingToTicket(ctx, f.ID, "", "", false); err == nil {
		t.Fatal("promotion succeeded despite rejected finding link")
	}
	var tickets int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tickets`).Scan(&tickets); err != nil {
		t.Fatal(err)
	}
	if tickets != 0 {
		t.Fatalf("failed promotion left %d orphan tickets", tickets)
	}
	if got := mustGet(t, s, f.ID); got.Status != FindingOpen || got.TicketKey != "" {
		t.Fatalf("failed promotion changed finding: %+v", got)
	}
}

func TestPromotedFindingNotAutoResolved(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	f := sustainOne(t, s, "src", FindingInput{Fingerprint: "p", Title: "P", Severity: "high"})
	if _, _, err := s.PromoteFindingToTicket(ctx, f.ID, "", "", false); err != nil {
		t.Fatalf("promote: %v", err)
	}
	if _, err := s.RecordFindings(ctx, "src", nil); err != nil {
		t.Fatalf("sweep omitting the promoted p: %v", err)
	}
	if got := mustGet(t, s, f.ID); got.Status != FindingPromoted {
		t.Errorf("status = %q, want promoted (never auto-resolved)", got.Status)
	}
}

func TestDismissRequiresReasonAndStatus(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	f := recordOne(t, s, "src", FindingInput{Fingerprint: "d", Title: "D", Severity: "low"})
	if _, err := s.DismissFinding(ctx, f.ID, "  "); err == nil {
		t.Error("expected error for blank reason")
	}
	got, err := s.DismissFinding(ctx, f.ID, "intended behavior")
	if err != nil {
		t.Fatalf("dismiss: %v", err)
	}
	if got.Status != FindingWontFix || got.DismissReason != "intended behavior" {
		t.Errorf("dismissed = %+v", got)
	}
	if _, err := s.DismissFinding(ctx, f.ID, "again"); err == nil {
		t.Error("expected error dismissing a wont_fix finding")
	}
}

func TestDismissFindingDoesNotOverwritePromotion(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	f := sustainOne(t, s, "src", FindingInput{Fingerprint: "promoted", Title: "Promoted", Severity: "high"})
	promoted, ticket, err := s.PromoteFindingToTicket(ctx, f.ID, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DismissFinding(ctx, f.ID, "not anymore"); err == nil {
		t.Fatal("dismissed a promoted finding")
	}
	got := mustGet(t, s, f.ID)
	if got.Status != FindingPromoted || got.TicketKey != ticket.Key || got.TicketKey != promoted.TicketKey {
		t.Fatalf("dismiss changed promoted finding: %+v", got)
	}
}

func TestListFiltersAndOrdering(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if _, err := s.RecordFindings(ctx, "sec", []FindingInput{
		{Fingerprint: "low1", Title: "low", Severity: "low"},
		{Fingerprint: "crit1", Title: "crit", Severity: "critical"},
		{Fingerprint: "med1", Title: "med", Severity: "medium"},
	}); err != nil {
		t.Fatalf("record: %v", err)
	}
	open, err := s.ListFindings(ctx, FindingFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(open) != 3 || open[0].Severity != SeverityCritical || open[2].Severity != SeverityLow {
		t.Errorf("ordering wrong: %v", severitiesOf(open))
	}
	crit, _ := s.ListFindings(ctx, FindingFilter{Severity: "critical"})
	if len(crit) != 1 || crit[0].Fingerprint != "crit1" {
		t.Errorf("severity filter = %v", crit)
	}
	none, _ := s.ListFindings(ctx, FindingFilter{Source: "other"})
	if len(none) != 0 {
		t.Errorf("source filter = %d, want 0", len(none))
	}
}

func TestListFindingsCursorContinuesSeverityOrder(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for _, input := range []ManualFinding{
		{Kind: "bug", Message: "critical", Severity: SeverityCritical, Source: "cursor"},
		{Kind: "bug", Message: "high old", Severity: SeverityHigh, Source: "cursor"},
		{Kind: "bug", Message: "high new", Severity: SeverityHigh, Source: "cursor"},
		{Kind: "bug", Message: "low", Severity: SeverityLow, Source: "cursor"},
	} {
		if _, err := s.AddFinding(ctx, input); err != nil {
			t.Fatal(err)
		}
	}
	first, err := s.ListFindings(ctx, FindingFilter{Limit: 2})
	if err != nil || len(first) != 2 {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	last := first[len(first)-1]
	second, err := s.ListFindings(ctx, FindingFilter{
		Limit: 3, AfterSeverity: last.Severity, AfterID: last.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int64]bool{}
	for _, finding := range append(first, second...) {
		if seen[finding.ID] {
			t.Fatalf("cursor repeated finding %d", finding.ID)
		}
		seen[finding.ID] = true
	}
	if len(seen) != 4 || second[len(second)-1].Severity != SeverityLow {
		t.Fatalf("cursor pages did not cover the ordered set: first=%+v second=%+v", first, second)
	}
}

func TestListHidesTerminalByDefault(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	f := recordOne(t, s, "src", FindingInput{Fingerprint: "gone", Title: "G", Severity: "low"})
	keep := recordOne(t, s, "src", FindingInput{Fingerprint: "keep", Title: "K", Severity: "high"})
	_ = keep
	if _, err := s.DismissFinding(ctx, f.ID, "noise"); err != nil {
		t.Fatalf("dismiss: %v", err)
	}
	def, _ := s.ListFindings(ctx, FindingFilter{})
	if len(def) != 1 || def[0].Fingerprint != "keep" {
		t.Errorf("default list = %v, want only keep", def)
	}
	all, _ := s.ListFindings(ctx, FindingFilter{All: true})
	if len(all) != 2 {
		t.Errorf("all list = %d, want 2", len(all))
	}
	explicit, _ := s.ListFindings(ctx, FindingFilter{Status: "wont_fix"})
	if len(explicit) != 1 || explicit[0].Fingerprint != "gone" {
		t.Errorf("status filter = %v", explicit)
	}
	negativeOnly, _ := s.ListFindings(ctx, FindingFilter{Status: "-resolved"})
	if len(negativeOnly) != 1 || negativeOnly[0].Fingerprint != "keep" {
		t.Errorf("negative-only status filter = %v, want default-terminal behavior", negativeOnly)
	}
	allNegative, _ := s.ListFindings(ctx, FindingFilter{Status: "-resolved", All: true})
	if len(allNegative) != 2 {
		t.Errorf("all negative-only status filter = %v, want 2", allNegative)
	}
}

func mustGet(t *testing.T, s *Store, id int64) Finding {
	t.Helper()
	f, err := s.GetFinding(context.Background(), id)
	if err != nil {
		t.Fatalf("get %d: %v", id, err)
	}
	return f
}

func severitiesOf(fs []Finding) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.Severity
	}
	return out
}
