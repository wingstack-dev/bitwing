package work

import (
	"context"
	"reflect"
	"testing"
	"time"
)

// idleRun starts a release-check run and backdates its last event by idle.
func idleRun(t *testing.T, s *Store, title string, idle time.Duration) ChecklistRun {
	t.Helper()
	run, err := s.StartChecklistRun(t.Context(), ChecklistStart{Name: "release-check", Title: title, Actor: "tester"})
	if err != nil {
		t.Fatal(err)
	}
	backdateRun(t, s, run.ID, idle)
	return run
}

func backdateRun(t *testing.T, s *Store, id int64, idle time.Duration) {
	t.Helper()
	stamp := time.Now().Add(-idle).UTC().Format(time.RFC3339)
	if _, err := s.db.ExecContext(t.Context(), `UPDATE checklist_runs SET updated_at=? WHERE id=?`, stamp, id); err != nil {
		t.Fatal(err)
	}
}

func TestInboxShowsInProgressRunsIdleLongerThanTheStalledThreshold(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	checklistFixture(t, s)
	day := 24 * time.Hour

	stalled := idleRun(t, s, "release v1.2", 4*day)
	checklistStep(t, s, stalled.ID, "verify", ChecklistStepDone)
	checklistStep(t, s, stalled.ID, "publish", ChecklistStepBlocked)
	backdateRun(t, s, stalled.ID, 4*day)
	older := idleRun(t, s, "release v1.1", 9*day)
	idleRun(t, s, "release v1.3", day)
	finished := idleRun(t, s, "release v1.0", 0)
	checklistStep(t, s, finished.ID, "verify", ChecklistStepDone)
	checklistStep(t, s, finished.ID, "publish", ChecklistStepDone)
	if _, err := s.FinishChecklistRun(ctx, finished.ID, ChecklistFinish{}); err != nil {
		t.Fatal(err)
	}
	backdateRun(t, s, finished.ID, 10*day)
	cancelled := idleRun(t, s, "release v0.9", 0)
	if _, err := s.CancelChecklistRun(ctx, cancelled.ID, ChecklistCancel{Reason: "superseded"}); err != nil {
		t.Fatal(err)
	}
	backdateRun(t, s, cancelled.ID, 10*day)

	inbox, err := s.NeedsHumanInbox(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, item := range inbox.Items {
		got = append(got, string(item.Kind)+" "+item.Run)
	}
	want := []string{"stalled " + older.Key, "stalled " + stalled.Key}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("inbox rows %v, want %v", got, want)
	}

	row := inbox.Items[1]
	if row.Subject != "release v1.2" || row.Detail != "publish blocked, idle 4d" || row.Action != "bitwing workflow next --run "+stalled.Key || row.Ticket != "" {
		t.Fatalf("stalled row = %+v", row)
	}
	if inbox.Items[0].Detail != "verify pending, idle 9d" {
		t.Fatalf("untouched run detail = %q", inbox.Items[0].Detail)
	}

	count, err := s.StalledRunItems(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(count) != 2 {
		t.Fatalf("stalled runs = %d, want 2", len(count))
	}
}

func TestStalledRunWithEveryRequiredStepDoneReadsReadyToFinish(t *testing.T) {
	s := openTestStore(t)
	checklistFixture(t, s)
	run := idleRun(t, s, "release v2", 0)
	checklistStep(t, s, run.ID, "verify", ChecklistStepDone)
	checklistStep(t, s, run.ID, "publish", ChecklistStepDone)
	backdateRun(t, s, run.ID, 5*24*time.Hour)

	items, err := s.StalledRunItems(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Detail != "ready to finish, idle 5d" {
		t.Fatalf("stalled rows = %+v", items)
	}
}

func TestInboxRanksDecisionsThenDueThenStalledThenAcks(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	checklistFixture(t, s)
	run := idleRun(t, s, "release v3", 30*24*time.Hour)

	due := dateUTC(time.Now()).AddDate(0, 0, 2)
	dated, err := s.CreateTicket(ctx, Ticket{Title: "rotate key", DueAt: &due})
	if err != nil {
		t.Fatal(err)
	}
	decided, err := s.CreateTicket(ctx, Ticket{Title: "needs a call"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RaiseEscalation(ctx, decided.ID, "agent", "which way?", TurnOwner); err != nil {
		t.Fatal(err)
	}
	finished, err := s.CreateTicket(ctx, Ticket{Title: "shipped"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE tickets SET status=?,workflow_state=?,updated_at=? WHERE id=?`, StatusDone, StatusDone, "2020-01-01T00:00:00Z", finished.ID); err != nil {
		t.Fatal(err)
	}

	inbox, err := s.NeedsHumanInbox(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, item := range inbox.Items {
		got = append(got, string(item.Kind)+" "+item.Ticket+item.Run)
	}
	want := []string{"decision " + decided.Key, "due " + dated.Key, "stalled " + run.Key, "ack " + finished.Key}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("inbox rows %v, want %v", got, want)
	}
}

// The threshold is elapsed time: a spring-forward night in a local zone must not
// shorten it, and a fractional-second stamp just past it must still count.
func TestStalledRunThresholdIsElapsedTimeAcrossDaylightSaving(t *testing.T) {
	s := openTestStore(t)
	checklistFixture(t, s)
	denver, err := time.LoadLocation("America/Denver")
	if err != nil {
		t.Skip("tzdata unavailable:", err)
	}
	afterSpringForward := time.Date(2027, 3, 16, 12, 0, 0, 0, denver)
	at := afterSpringForward
	stamp := func(id int64, idle time.Duration) {
		t.Helper()
		value := at.Add(-idle).UTC().Format(time.RFC3339Nano)
		if _, err := s.db.ExecContext(t.Context(), `UPDATE checklist_runs SET updated_at=? WHERE id=?`, value, id); err != nil {
			t.Fatal(err)
		}
	}
	start := func(title string) ChecklistRun {
		t.Helper()
		run, err := s.StartChecklistRun(t.Context(), ChecklistStart{Name: "release-check", Title: title, Actor: "tester"})
		if err != nil {
			t.Fatal(err)
		}
		return run
	}
	short := start("idle 71.5h")
	stamp(short.ID, 71*time.Hour+30*time.Minute)
	past := start("idle 72h and half a second")
	stamp(past.ID, 72*time.Hour+500*time.Millisecond)

	items, err := s.stalledRunItemsAt(t.Context(), at)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Run != past.Key || items[0].Detail != "verify pending, idle 3d" {
		t.Fatalf("stalled rows = %+v, want only %s idle 3d", items, past.Key)
	}
}
