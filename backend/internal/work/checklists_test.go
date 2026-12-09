package work

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func checklistFixture(t *testing.T, s *Store) ChecklistDefinition {
	t.Helper()
	def, err := s.PublishChecklist(t.Context(), ChecklistPublish{Definition: ChecklistDefinition{Name: "release-check", Title: "Release", Instructions: "Release the scoped candidate", Steps: []ChecklistStepDefinition{
		{Key: "verify", Title: "Verify", Instructions: "Record verification", Required: true},
		{Key: "publish", Title: "Publish", Instructions: "Record publication", Required: true},
		{Key: "announce", Title: "Announce", Instructions: "Share an announcement"},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return def
}

func checklistStart(t *testing.T, s *Store) ChecklistRun {
	t.Helper()
	run, err := s.StartChecklistRun(t.Context(), ChecklistStart{Name: "release-check", Actor: "tester", Context: "candidate revision", Repo: "example"})
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func checklistStep(t *testing.T, s *Store, id int64, key, status string) ChecklistRun {
	t.Helper()
	run, err := s.UpdateChecklistStep(t.Context(), id, key, ChecklistStepUpdate{Status: status, Evidence: "verification output", Note: "recorded reason", Actor: "tester"})
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func TestChecklistRunEnforcesChecklistAndKeepsEvidenceHistory(t *testing.T) {
	s := openTestStore(t)
	checklistFixture(t, s)
	run := checklistStart(t, s)
	if run.Key != "WR-1" || run.Status != ChecklistRunInProgress || len(run.Events) != 1 || len(run.Steps) != 3 {
		t.Fatalf("new run: %+v", run)
	}
	if _, err := s.FinishChecklistRun(t.Context(), run.ID, ChecklistFinish{}); err == nil {
		t.Fatal("finished incomplete run")
	}
	cases := []struct {
		key   string
		input ChecklistStepUpdate
	}{
		{"verify", ChecklistStepUpdate{Status: ChecklistStepDone}},
		{"verify", ChecklistStepUpdate{Status: ChecklistStepSkipped, Note: "skip"}},
		{"verify", ChecklistStepUpdate{Status: ChecklistStepBlocked}},
		{"announce", ChecklistStepUpdate{Status: ChecklistStepSkipped}},
		{"publish", ChecklistStepUpdate{Status: ChecklistStepInProgress}},
		{"publish", ChecklistStepUpdate{Status: ChecklistStepDone, Evidence: "yes"}},
	}
	for _, test := range cases {
		if _, err := s.UpdateChecklistStep(t.Context(), run.ID, test.key, test.input); err == nil {
			t.Fatalf("accepted %+v", test)
		}
	}
	unchanged, err := s.GetChecklistRun(t.Context(), run.ID)
	if err != nil || len(unchanged.Events) != 1 || unchanged.Steps[0].Revision != 0 {
		t.Fatalf("rejected edits mutated run: %+v %v", unchanged, err)
	}
	checklistStep(t, s, run.ID, "verify", ChecklistStepBlocked)
	next, err := s.NextChecklistStep(t.Context(), run.ID)
	if next.Title != "Release" || next.Context != "candidate revision" || next.Repo != "example" || next.Instructions != "Release the scoped candidate" {
		t.Fatalf("next lost run scope: %+v", next)
	}
	if err != nil || next.Step == nil || next.Step.Status != ChecklistStepBlocked || next.ReadyToFinish {
		t.Fatalf("blocked next: %+v %v", next, err)
	}
	checklistStep(t, s, run.ID, "verify", ChecklistStepDone)
	checklistStep(t, s, run.ID, "publish", ChecklistStepInProgress)
	if _, err := s.UpdateChecklistStep(t.Context(), run.ID, "verify", ChecklistStepUpdate{Status: ChecklistStepPending}); err == nil || !strings.Contains(err.Error(), "publish") {
		t.Fatalf("regression did not identify downstream: %v", err)
	}
	checklistStep(t, s, run.ID, "publish", ChecklistStepDone)
	next, err = s.NextChecklistStep(t.Context(), run.ID)
	if err != nil || !next.ReadyToFinish || next.Step.Key != "announce" {
		t.Fatalf("ready next: %+v %v", next, err)
	}
	completed, err := s.FinishChecklistRun(t.Context(), run.ID, ChecklistFinish{Actor: "finisher", Note: "verified"})
	if err != nil {
		t.Fatal(err)
	}
	if completed.Status != ChecklistRunDone || completed.CompletedAt == nil || completed.Steps[2].Status != ChecklistStepPending {
		t.Fatalf("completion: %+v", completed)
	}
	if len(completed.Events) != 6 || completed.Events[1].Evidence != "verification output" || completed.Events[5].Actor != "finisher" {
		t.Fatalf("audit: %+v", completed.Events)
	}
	replay, err := s.FinishChecklistRun(t.Context(), run.ID, ChecklistFinish{})
	if err != nil || len(replay.Events) != len(completed.Events) {
		t.Fatalf("repeat finish: %+v %v", replay, err)
	}
	if _, err := s.UpdateChecklistStep(t.Context(), run.ID, "announce", ChecklistStepUpdate{Status: ChecklistStepSkipped, Note: "late"}); err == nil {
		t.Fatal("edited finished run")
	}
	if _, err := s.CancelChecklistRun(t.Context(), run.ID, ChecklistCancel{Reason: "late"}); err == nil {
		t.Fatal("cancelled finished run")
	}
	next, err = s.NextChecklistStep(t.Context(), run.ID)
	if err != nil || next.Step != nil || next.ReadyToFinish {
		t.Fatalf("terminal next: %+v %v", next, err)
	}
	for _, table := range []string{"tickets", "groups"} {
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil || n != 0 {
			t.Fatalf("workflow created %s: count=%d err=%v", table, n, err)
		}
	}
}

func TestChecklistVersionsSnapshotsAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workflow.db")
	ctx := context.Background()
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	def := checklistFixture(t, s)
	run := checklistStart(t, s)
	def.Version = 0
	def.Title = "Changed"
	def.Steps[0].Instructions = "Different verification"
	stale := 0
	if _, err := s.PublishChecklist(ctx, ChecklistPublish{Definition: def, ExpectedVersion: &stale}); !errors.Is(err, ErrChecklistConflict) {
		t.Fatalf("expected publish conflict: %v", err)
	}
	latest := 1
	published, err := s.PublishChecklist(ctx, ChecklistPublish{Definition: def, ExpectedVersion: &latest})
	if err != nil || published.Version != 2 {
		t.Fatalf("new version: %+v %v", published, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	persisted, err := s.GetChecklistRun(ctx, run.ID)
	if err != nil || persisted.Version != 1 || persisted.Definition.Title != "Release" || persisted.Steps[0].Instructions != "Record verification" {
		t.Fatalf("snapshot: %+v %v", persisted, err)
	}
	newer := checklistStart(t, s)
	if newer.Version != 2 || newer.Steps[0].Instructions != "Different verification" {
		t.Fatalf("new run: %+v", newer)
	}
	defs, err := s.ListChecklists(ctx)
	if err != nil || len(defs) != 1 || defs[0].Version != 2 {
		t.Fatalf("latest definitions: %+v %v", defs, err)
	}
	cancelled, err := s.CancelChecklistRun(ctx, run.ID, ChecklistCancel{Reason: "superseded", Actor: "tester"})
	if err != nil || cancelled.Status != ChecklistRunCancelled {
		t.Fatalf("cancel: %+v %v", cancelled, err)
	}
	if _, err := s.FinishChecklistRun(ctx, run.ID, ChecklistFinish{}); err == nil {
		t.Fatal("finished cancelled run")
	}
	if _, err := s.UpdateChecklistStep(ctx, run.ID, "verify", ChecklistStepUpdate{Status: ChecklistStepDone, Evidence: "late"}); err == nil {
		t.Fatal("edited cancelled run")
	}
	if _, err := s.CancelChecklistRun(ctx, newer.ID, ChecklistCancel{}); err == nil {
		t.Fatal("cancelled without reason")
	}
}

func TestChecklistIdempotencyRevisionAndAtomicEvents(t *testing.T) {
	s := openTestStore(t)
	checklistFixture(t, s)
	input := ChecklistStart{Name: "release-check", IdempotencyKey: "start-once"}
	run, err := s.StartChecklistRun(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.StartChecklistRun(t.Context(), input)
	if err != nil || again.ID != run.ID {
		t.Fatalf("start replay: %+v %v", again, err)
	}
	input.Title = "different"
	if _, err := s.StartChecklistRun(t.Context(), input); !errors.Is(err, ErrChecklistConflict) {
		t.Fatalf("start key conflict: %v", err)
	}
	revision := 0
	update := ChecklistStepUpdate{Status: ChecklistStepDone, Evidence: "proof", ExpectedRevision: &revision, IdempotencyKey: "verify-once"}
	done, err := s.UpdateChecklistStep(t.Context(), run.ID, "verify", update)
	if err != nil {
		t.Fatal(err)
	}
	again, err = s.UpdateChecklistStep(t.Context(), run.ID, "verify", update)
	if err != nil || len(again.Events) != len(done.Events) || again.Steps[0].Revision != 1 {
		t.Fatalf("step replay: %+v %v", again, err)
	}
	update.Evidence = "different"
	if _, err := s.UpdateChecklistStep(t.Context(), run.ID, "verify", update); !errors.Is(err, ErrChecklistConflict) {
		t.Fatalf("step key conflict: %v", err)
	}
	update.IdempotencyKey = ""
	if _, err := s.UpdateChecklistStep(t.Context(), run.ID, "verify", update); !errors.Is(err, ErrChecklistConflict) {
		t.Fatalf("revision conflict: %v", err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER reject_checklist_event BEFORE INSERT ON checklist_run_events BEGIN SELECT RAISE(ABORT,'event rejected'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateChecklistStep(t.Context(), run.ID, "publish", ChecklistStepUpdate{Status: ChecklistStepDone, Evidence: "proof"}); err == nil {
		t.Fatal("ignored rejected audit event")
	}
	after, err := s.GetChecklistRun(t.Context(), run.ID)
	if err != nil || after.Steps[1].Status != ChecklistStepPending || len(after.Events) != 2 {
		t.Fatalf("failed update escaped transaction: %+v %v", after, err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER reject_checklist_event`); err != nil {
		t.Fatal(err)
	}
	checklistStep(t, s, run.ID, "publish", ChecklistStepDone)
	if _, err := s.FinishChecklistRun(t.Context(), run.ID, ChecklistFinish{}); err != nil {
		t.Fatal(err)
	}
	update.Evidence = "proof"
	update.IdempotencyKey = "verify-once"
	if replay, err := s.UpdateChecklistStep(t.Context(), run.ID, "verify", update); err != nil || replay.Status != ChecklistRunDone {
		t.Fatalf("terminal replay: %+v %v", replay, err)
	}
}

func TestChecklistConcurrentRevisionAllowsOneWriter(t *testing.T) {
	s := openTestStore(t)
	checklistFixture(t, s)
	run := checklistStart(t, s)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	revision := 0
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.UpdateChecklistStep(context.Background(), run.ID, "verify", ChecklistStepUpdate{Status: ChecklistStepDone, Evidence: "proof", ExpectedRevision: &revision})
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success, conflict := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, ErrChecklistConflict) {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("success=%d conflict=%d", success, conflict)
	}
}

func TestChecklistRunPaginationFiltersBeforeLimit(t *testing.T) {
	s := openTestStore(t)
	checklistFixture(t, s)
	for i := range 7 {
		run := checklistStart(t, s)
		if i%2 == 0 {
			if _, err := s.CancelChecklistRun(t.Context(), run.ID, ChecklistCancel{Reason: "test"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	page, err := s.PageChecklistRuns(t.Context(), ChecklistRunFilter{Status: ChecklistRunCancelled, Repo: "example", Name: "release-check", Page: 2, Limit: 2})
	if err != nil || page.Total != 4 || page.Pages != 2 || len(page.Runs) != 2 || page.Runs[0].Key != "WR-3" || page.Runs[0].RequiredTotal != 2 {
		t.Fatalf("page: %+v %v", page, err)
	}
	page, err = s.PageChecklistRuns(t.Context(), ChecklistRunFilter{Query: "wr-7"})
	if err != nil || page.Total != 1 || page.Runs[0].Key != "WR-7" {
		t.Fatalf("search: %+v %v", page, err)
	}
	for _, input := range []ChecklistRunFilter{{Limit: 201}, {Status: "unknown"}} {
		if _, err := s.PageChecklistRuns(t.Context(), input); err == nil {
			t.Fatalf("accepted %+v", input)
		}
	}
}

func TestChecklistConcurrentStartReplayAndFinish(t *testing.T) {
	s := openTestStore(t)
	checklistFixture(t, s)
	var wg sync.WaitGroup
	runs := make(chan ChecklistRun, 2)
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			run, err := s.StartChecklistRun(context.Background(), ChecklistStart{Name: "release-check", IdempotencyKey: "concurrent-start"})
			runs <- run
			errs <- err
		}()
	}
	wg.Wait()
	close(runs)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	for run := range runs {
		if run.Key != "WR-1" || len(run.Events) != 1 {
			t.Fatalf("duplicate start: %+v", run)
		}
	}
	checklistStep(t, s, 1, "verify", ChecklistStepDone)
	checklistStep(t, s, 1, "publish", ChecklistStepDone)
	errs = make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, err := s.FinishChecklistRun(context.Background(), 1, ChecklistFinish{})
		errs <- err
	}()
	go func() {
		defer wg.Done()
		_, err := s.UpdateChecklistStep(context.Background(), 1, "publish", ChecklistStepUpdate{Status: ChecklistStepPending})
		errs <- err
	}()
	wg.Wait()
	close(errs)
	success := 0
	for err := range errs {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("concurrent finish/regression successes=%d", success)
	}
	run, err := s.GetChecklistRun(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status == ChecklistRunDone && run.Steps[1].Status != ChecklistStepDone {
		t.Fatalf("finished with regressed required step: %+v", run)
	}
}
