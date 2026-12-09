package work

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestInboxShowsOpenTicketsOverdueOrDueWithinAWeek(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	today := dateUTC(time.Now())
	dueOn := func(title string, days int) Ticket {
		t.Helper()
		due := today.AddDate(0, 0, days)
		ticket, err := s.CreateTicket(ctx, Ticket{Title: title, DueAt: &due})
		if err != nil {
			t.Fatal(err)
		}
		return ticket
	}
	overdue := dueOn("overdue rotation", -2)
	soon := dueOn("rotation in three days", 3)
	dueOn("rotation in ten days", 10)
	snoozed := dueOn("snoozed rotation", 1)
	until := time.Now().Add(48 * time.Hour)
	if _, err := s.SnoozeTicket(ctx, snoozed.ID, SnoozeUpdate{Until: &until}); err != nil {
		t.Fatal(err)
	}
	done := dueOn("finished rotation", 1)
	if _, err := s.db.ExecContext(ctx, `UPDATE tickets SET status=?,workflow_state=? WHERE id=?`, StatusDone, StatusDone, done.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTicket(ctx, Ticket{Title: "undated work"}); err != nil {
		t.Fatal(err)
	}
	decided, err := s.CreateTicket(ctx, Ticket{Title: "needs a call"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RaiseEscalation(ctx, decided.ID, "agent", "which way?", TurnOwner); err != nil {
		t.Fatal(err)
	}

	inbox, err := s.NeedsHumanInbox(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, item := range inbox.Items {
		got = append(got, string(item.Kind)+" "+item.Ticket)
	}
	want := []string{
		"decision " + decided.Key,
		"due " + overdue.Key,
		"due " + soon.Key,
		"ack " + done.Key,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("inbox rows %v, want %v", got, want)
	}

	row := inbox.Items[2]
	wantDetail := "due in 3d (" + today.AddDate(0, 0, 3).Format(DateLayout) + ")"
	if row.Detail != wantDetail || row.Subject != soon.Title || row.Action != "bitwing ticket show -i "+soon.Key {
		t.Fatalf("due row = %+v, want detail %q", row, wantDetail)
	}
	if !strings.HasPrefix(inbox.Items[1].Detail, "overdue 2d (") {
		t.Fatalf("overdue row detail = %q", inbox.Items[1].Detail)
	}

	hidden, err := s.NeedsHumanInbox(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	dueRows := 0
	for _, item := range hidden.Items {
		if item.Kind == AwaitDue {
			dueRows++
		}
	}
	if dueRows != 2 || hidden.HiddenAcks != 1 {
		t.Fatalf("default view shows %d due rows and hides %d acks, want 2 and 1", dueRows, hidden.HiddenAcks)
	}
}
