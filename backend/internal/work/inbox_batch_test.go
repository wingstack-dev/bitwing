package work

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

func (s *Store) legacyNeedsHumanInbox(ctx context.Context, includeAcks bool) (NeedsHuman, error) {
	items, err := s.legacyAttentionItems(ctx)
	if err != nil {
		return NeedsHuman{}, err
	}
	if includeAcks {
		return NeedsHuman{Items: items}, nil
	}
	gating := make([]AttentionItem, 0, len(items))
	hidden := 0
	for _, it := range items {
		if !it.Kind.Gating() {
			hidden++
			continue
		}
		gating = append(gating, it)
	}
	return NeedsHuman{Items: gating, HiddenAcks: hidden}, nil
}

// legacyAttentionItems flattens every awaiting-human signal into one ranked list,
// sorted by kind precedence then oldest first. Chore-scoped rows enter the same
// ranking as ticket-scoped ones rather than hiding in a separate console.
func (s *Store) legacyAttentionItems(ctx context.Context) ([]AttentionItem, error) {
	candidates, err := s.legacyAttentionTickets(ctx)
	if err != nil {
		return nil, err
	}
	chores, err := s.choreAttentionItems(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]AttentionItem, 0, len(candidates)+len(chores))
	items = append(items, chores...)
	for _, t := range candidates {
		awaits, err := s.TicketAwaiting(ctx, t.ID)
		if err != nil {
			return nil, err
		}
		for _, a := range awaits {
			items = append(items, AttentionItem{
				Kind:    a.Kind,
				Ticket:  t.Key,
				Subject: t.Title,
				Since:   a.Since,
				By:      a.By,
				Detail:  a.Detail,
				Commits: a.Commits,
				Action:  a.Action,
			})
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		ri, rj := attentionRank(items[i].Kind), attentionRank(items[j].Kind)
		if ri != rj {
			return ri < rj
		}
		return items[i].Since.Before(items[j].Since)
	})
	return items, nil
}

// legacyAttentionTickets returns the deduplicated set of tickets with open owner
// decisions or unacknowledged completion, bounding the TicketAwaiting fan-out.
func (s *Store) legacyAttentionTickets(ctx context.Context) ([]Ticket, error) {
	seen := make(map[int64]bool)
	out := make([]Ticket, 0)
	add := func(ts []Ticket, includeTerminal bool) {
		for _, t := range ts {
			if (!includeTerminal && t.Terminal()) || seen[t.ID] {
				continue
			}
			seen[t.ID] = true
			out = append(out, t)
		}
	}

	escalated, err := s.ListTickets(ctx, TicketFilter{Escalated: true, All: true})
	if err != nil {
		return nil, err
	}
	add(escalated, true)

	unacked := false
	done, err := s.ListTickets(ctx, TicketFilter{Status: StatusDone, Acknowledged: &unacked, All: true})
	if err != nil {
		return nil, err
	}
	for _, t := range done {
		if seen[t.ID] {
			continue
		}
		seen[t.ID] = true
		out = append(out, t)
	}

	return out, nil
}

func seedInboxHistory(t testing.TB, s *Store, count int) {
	t.Helper()
	if count == 0 {
		return
	}
	_, err := s.db.ExecContext(context.Background(), `WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<?)
 INSERT INTO tickets(title,body,status,workflow_key,workflow_version,workflow_state,priority,created_at,updated_at)
 SELECT 'hidden '||x, printf('%1500s','body'),'done',?,?,'done','P2','2026-01-01T00:00:00Z','2026-01-02T00:00:00Z' FROM n`, count, DefaultWorkflowKey, DefaultWorkflowVersion)
	if err != nil {
		t.Fatal(err)
	}
}

func TestInboxHiddenAcknowledgementsDoNotReadDetails(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	seedInboxHistory(t, s, 1000)
	for _, table := range []string{"ticket_labels", "ticket_events"} {
		if _, err := s.db.ExecContext(ctx, "DROP TABLE "+table); err != nil {
			t.Fatal(err)
		}
	}
	inbox, err := s.NeedsHumanInbox(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if inbox.HiddenAcks != 1000 || len(inbox.Items) != 0 {
		t.Fatalf("unexpected inbox: %+v", inbox)
	}
}

func TestInboxMatchesIndividualAwaiting(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	seedInboxHistory(t, s, 8)
	for _, id := range []int64{1, 3, 5} {
		if _, err := s.RaiseEscalation(ctx, id, "agent", "a question", TurnOwner); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.HandOffEscalation(ctx, 3, "owner", TurnAgent, "handled"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE escalations SET created_at='2026-01-01T00:00:00Z'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO ticket_events(ticket_id,kind,from_value,to_value,actor,created_at) VALUES
 (1,'status','triage','done','agent','2026-01-03T00:00:00Z'),
 (1,'status','triage','done','agent','2026-01-01T00:00:00Z'),
 (5,'status','triage','done','agent','2026-01-02T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	def, err := s.PutWorkflow(ctx, WorkflowDefinition{Key: "inbox-custom", InitialState: StatusDone, States: []WorkflowState{{Name: StatusDone, Label: "Active", Order: 10, Turn: TurnAgent}}})
	if err != nil {
		t.Fatal(err)
	}
	custom, err := s.CreateTicket(ctx, Ticket{Title: "custom done", WorkflowKey: def.Key})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RaiseEscalation(ctx, custom.ID, "agent", "custom decision", ""); err != nil {
		t.Fatal(err)
	}

	for _, statement := range []string{
		`UPDATE tickets SET acknowledged_at='2026-01-02T00:00:00Z' WHERE id=2`,
		`UPDATE tickets SET status='cancelled',workflow_state='cancelled' WHERE id=4`,
		`UPDATE escalations SET audience='' WHERE ticket_id=5`,
		`INSERT INTO escalations(ticket_id,question,raised_by,status,audience,created_at) VALUES
  (6,'older owner','agent','open','owner','2026-01-01T00:00:00Z'),
  (6,'newer agent','owner','open','agent','2026-01-01T00:00:00Z')`,
	} {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE escalations SET audience=? WHERE ticket_id=1`, "\u00a0owner\t"); err != nil {
		t.Fatal(err)
	}
	addChore(t, s, Chore{
		Name: "inbox-chore", Prompt: "inspect", Executor: "script", Cadence: "1m", Enabled: true,
		Contract: schedulerContract(ChoreScheduleInterval, "1m"),
	})
	result, err := s.db.ExecContext(ctx, `INSERT INTO chore_runs(chore_name,status,holder,executor,cadence,prompt,policy_refs,contract_json,report,reason,started_at,completed_at)
  VALUES ('inbox-chore','failed','runner','script','1m','inspect','[]','{}','','fixture failure','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}
	runID, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO chore_scheduler_runs(run_id,root_run_id,trigger_kind,attempt,claim_timeout,claim_expires_at,max_attempts,escalate_after,escalation_audience,escalation_due)
  VALUES (?,?,'interval',2,'5m','2026-01-01T00:00:00Z',2,1,'lead',1)`, runID, runID); err != nil {
		t.Fatal(err)
	}
	for _, all := range []bool{false, true} {
		want, err := s.legacyNeedsHumanInbox(ctx, all)
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.NeedsHumanInbox(ctx, all)
		if err != nil {
			t.Fatal(err)
		}
		if !all && (got.HiddenAcks != 6 || len(got.Items) != 4) {
			t.Fatalf("hidden count/decisions = %+v", got)
		}
		if got.Items[0].Chore != "inbox-chore" {
			t.Fatal("equal-time chore no longer precedes ticket decisions")
		}
		if all {
			wantKeys := []string{TicketKey(1), TicketKey(6), TicketKey(5), TicketKey(3), TicketKey(8), TicketKey(7)}
			var keys []string
			for _, item := range got.Items {
				if item.Kind == AwaitAck {
					keys = append(keys, item.Ticket)
				}
			}
			if !reflect.DeepEqual(keys, wantKeys) {
				t.Fatalf("ack order %v, want %v", keys, wantKeys)
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("all=%v got=%+v want=%+v", all, got, want)
		}
	}
}

func BenchmarkInboxHistory(b *testing.B) {
	for _, count := range []int{0, 100, 1000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			template, err := migratedTestStoreTemplate()
			if err != nil {
				b.Fatal(err)
			}
			path := filepath.Join(b.TempDir(), "inbox.db")
			if err := os.WriteFile(path, template, 0o600); err != nil {
				b.Fatal(err)
			}
			s, err := openWritableStore(path)
			if err != nil {
				b.Fatal(err)
			}
			defer s.Close()
			seedInboxHistory(b, s, count)
			for _, all := range []bool{false, true} {
				b.Run(fmt.Sprintf("all=%v", all), func(b *testing.B) {
					for _, impl := range []struct {
						name string
						read func(context.Context, bool) (NeedsHuman, error)
					}{
						{"legacy", s.legacyNeedsHumanInbox}, {"batched", s.NeedsHumanInbox},
					} {
						b.Run(impl.name, func(b *testing.B) {
							b.ReportAllocs()
							for b.Loop() {
								inbox, err := impl.read(context.Background(), all)
								if err != nil {
									b.Fatal(err)
								}
								if all && len(inbox.Items) != count || !all && inbox.HiddenAcks != count {
									b.Fatalf("unexpected inbox count: %+v", inbox)
								}
							}
							inbox, err := impl.read(context.Background(), all)
							if err != nil {
								b.Fatal(err)
							}
							body, err := json.Marshal(inbox)
							if err != nil {
								b.Fatal(err)
							}
							b.ReportMetric(float64(len(body)), "response_bytes")
						})
					}
				})
			}
		})
	}
}

func TestInboxHiddenHistoryHasBoundedAllocations(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	read := func() {
		if _, err := s.NeedsHumanInbox(ctx, false); err != nil {
			t.Fatal(err)
		}
	}
	baseline := testing.AllocsPerRun(3, read)
	seedInboxHistory(t, s, 1000)
	grown := testing.AllocsPerRun(3, read)
	if grown > baseline+100 {
		t.Fatalf("hidden rows added per-ticket work: %.0f -> %.0f allocations", baseline, grown)
	}
}

func TestInboxPropagatesCancelledRead(t *testing.T) {
	s := openTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, all := range []bool{false, true} {
		if _, err := s.NeedsHumanInbox(ctx, all); err == nil {
			t.Fatal("cancelled inbox read succeeded")
		}
	}
}
