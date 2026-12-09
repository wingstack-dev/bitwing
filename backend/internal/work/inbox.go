package work

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"time"
)

// NeedsHuman is one ranked list with a row per thing awaiting a human, each
// naming what is awaited and the one action that resolves it.
type NeedsHuman struct {
	Items []AttentionItem `json:"items"`
	// HiddenAcks counts ack rows the default view excluded, so they stay
	// discoverable rather than silently dropped. Zero when acks are included.
	HiddenAcks int `json:"hidden_acks,omitempty"`
}

func (n NeedsHuman) Empty() bool {
	return len(n.Items) == 0
}

// NeedsHumanInbox gathers everything awaiting the human into one ranked view,
// ordered decisions, then due tickets, then stalled workflow runs, then
// acknowledgements, with the longest wait leading within a kind.
//
// includeAcks false drops the ack rows, which gate nothing, and counts them in
// HiddenAcks.
func (s *Store) NeedsHumanInbox(ctx context.Context, includeAcks bool) (NeedsHuman, error) {
	at := time.Now()
	decisions, err := s.ticketDecisionItems(ctx, at)
	if err != nil {
		return NeedsHuman{}, err
	}
	chores, err := s.choreAttentionItems(ctx)
	if err != nil {
		return NeedsHuman{}, err
	}
	due, err := s.dueSoonTicketsAt(ctx, at)
	if err != nil {
		return NeedsHuman{}, err
	}
	stalled, err := s.stalledRunItemsAt(ctx, at)
	if err != nil {
		return NeedsHuman{}, err
	}
	inbox := NeedsHuman{Items: make([]AttentionItem, 0, len(decisions)+len(chores)+len(due)+len(stalled))}
	inbox.Items = append(inbox.Items, chores...)
	inbox.Items = append(inbox.Items, decisions...)
	for _, t := range due {
		inbox.Items = append(inbox.Items, dueAttentionItem(t, at))
	}
	inbox.Items = append(inbox.Items, stalled...)
	if includeAcks {
		acks, err := s.ticketAcknowledgementItems(ctx, at)
		if err != nil {
			return NeedsHuman{}, err
		}
		inbox.Items = append(inbox.Items, acks...)
	} else if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM tickets t WHERE `+unacknowledgedTicketPredicate+` AND `+activeTicketSnoozeSQL(),
		DefaultWorkflowKey, DefaultWorkflowVersion, StatusDone, at.UTC().Format(snoozeTimeLayout)).Scan(&inbox.HiddenAcks); err != nil {
		return NeedsHuman{}, err
	}
	sort.SliceStable(inbox.Items, func(i, j int) bool {
		ri, rj := attentionRank(inbox.Items[i].Kind), attentionRank(inbox.Items[j].Kind)
		if ri != rj {
			return ri < rj
		}
		return inbox.Items[i].Since.Before(inbox.Items[j].Since)
	})
	return inbox, nil
}

// DueSoonTickets lists open, unsnoozed tickets that are overdue or due within
// DueSoonWindow days: the set the inbox shows as due rows.
func (s *Store) DueSoonTickets(ctx context.Context) ([]Ticket, error) {
	return s.dueSoonTicketsAt(ctx, time.Now())
}

// Reuses the ticket list's due-within filter, so the inbox and
// `ticket list --due-within` agree on what is due soon.
func (s *Store) dueSoonTicketsAt(ctx context.Context, at time.Time) ([]Ticket, error) {
	window := DueSoonWindow
	return s.listTicketsAt(ctx, TicketFilter{DueWithin: &window}, at)
}

// Since is the day the due-soon window opened, so the age reads as how long the
// obligation has been in view and the earliest due date leads its kind.
func dueAttentionItem(t Ticket, at time.Time) AttentionItem {
	due := dateUTC(*t.DueAt)
	_, when := dueSoonTerm(t.DueAt, at)
	return AttentionItem{
		Kind: AwaitDue, Ticket: t.Key, Subject: t.Title,
		Since:   due.AddDate(0, 0, -DueSoonWindow),
		Detail:  fmt.Sprintf("%s (%s)", when, due.Format(DateLayout)),
		Commits: fmt.Sprintf("Showing %s changes nothing. Finishing it, snoozing it, or moving its due date more than %d days out clears the row.", t.Key, DueSoonWindow),
		Action:  fmt.Sprintf("bitwing ticket show -i %s", t.Key),
	}
}

// StalledRunDays is how long an in-progress workflow run may go without an
// event before the inbox shows it as stalled.
const StalledRunDays = 3

// stalledRunAfter is StalledRunDays as elapsed time, so the cutoff does not
// move with daylight saving.
const stalledRunAfter = StalledRunDays * 24 * time.Hour

// StalledRunItems lists the in-progress workflow runs with no event for more
// than StalledRunDays days: the set the inbox shows as stalled rows.
func (s *Store) StalledRunItems(ctx context.Context) ([]AttentionItem, error) {
	return s.stalledRunItemsAt(ctx, time.Now())
}

// Every run event also writes the run's updated_at, so it is the time of the
// last event. Since is that time, so the longest-idle run leads its kind.
// The threshold is applied to parsed times rather than in SQL, because stored
// stamps may carry fractional seconds that a string comparison misorders.
func (s *Store) stalledRunItemsAt(ctx context.Context, at time.Time) ([]AttentionItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id,r.title,r.updated_at,s.step_key,s.status
  FROM checklist_runs r LEFT JOIN checklist_run_steps s ON s.run_id=r.id AND s.position=(
   SELECT min(u.position) FROM checklist_run_steps u JOIN json_each(r.definition_json,'$.steps') d ON json_extract(d.value,'$.key')=u.step_key
   WHERE u.run_id=r.id AND u.status<>? AND json_extract(d.value,'$.required')=1)
  WHERE r.status=?
  ORDER BY r.updated_at,r.id`, ChecklistStepDone, ChecklistRunInProgress)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var items []AttentionItem
	for rows.Next() {
		var id int64
		var title, updated string
		var step, status sql.NullString
		if err := rows.Scan(&id, &title, &updated, &step, &status); err != nil {
			return nil, err
		}
		since := parseTime(updated)
		if at.Sub(since) <= stalledRunAfter {
			continue
		}
		where := "ready to finish"
		if step.Valid {
			where = step.String + " " + status.String
		}
		key := ChecklistRunKey(id)
		items = append(items, AttentionItem{
			Kind: AwaitStalled, Run: key, Subject: title, Since: since,
			Detail:  fmt.Sprintf("%s, idle %dd", where, int(at.Sub(since).Hours()/24)),
			Commits: fmt.Sprintf("Showing %s changes nothing. Recording a step, finishing the run, or cancelling it clears the row.", key),
			Action:  fmt.Sprintf("bitwing workflow next --run %s", key),
		})
	}
	return items, rows.Err()
}

const unacknowledgedTicketPredicate = `t.workflow_key = ? AND t.workflow_version = ? AND t.status = ? AND t.acknowledged_at = ''`

func (s *Store) ticketDecisionItems(ctx context.Context, at time.Time) ([]AttentionItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.id,t.title,e.question,e.raised_by,e.audience,e.created_at
  FROM escalations e JOIN tickets t ON t.id=e.ticket_id
  WHERE `+activeTicketSnoozeSQL()+` AND e.status=? AND NOT EXISTS (SELECT 1 FROM escalations later
   WHERE later.ticket_id=e.ticket_id AND later.status=? AND later.id>e.id)
  ORDER BY t.id DESC`, at.UTC().Format(snoozeTimeLayout), EscalationOpen, EscalationOpen)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var items []AttentionItem
	for rows.Next() {
		var id int64
		var title, created string
		var escalation Escalation
		if err := rows.Scan(&id, &title, &escalation.Question, &escalation.RaisedBy, &escalation.Audience, &created); err != nil {
			return nil, err
		}
		if NormalizeTurn(escalation.EffectiveAudience()) != TurnOwner {
			continue
		}
		escalation.CreatedAt = parseTime(created)
		key := TicketKey(id)
		items = append(items, ticketAttentionItem(key, title, decisionAwaiting(key, escalation)))
	}
	return items, rows.Err()
}

func (s *Store) ticketAcknowledgementItems(ctx context.Context, at time.Time) ([]AttentionItem, error) {
	// perf: only explicit acknowledgement views read completion timestamps; hidden history stays a SQL count.
	rows, err := s.db.QueryContext(ctx, `SELECT t.id,t.title,t.updated_at,
  (SELECT e.created_at FROM ticket_events e WHERE e.ticket_id=t.id AND e.kind=? AND e.to_value=? ORDER BY e.id DESC LIMIT 1)
  FROM tickets t WHERE `+unacknowledgedTicketPredicate+` AND `+activeTicketSnoozeSQL()+`
  ORDER BY EXISTS(SELECT 1 FROM escalations e WHERE e.ticket_id=t.id AND e.status=?) DESC,t.id DESC`,
		EventStatus, StatusDone, DefaultWorkflowKey, DefaultWorkflowVersion, StatusDone, at.UTC().Format(snoozeTimeLayout), EscalationOpen)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var items []AttentionItem
	for rows.Next() {
		var id int64
		var title, updated string
		var completed sql.NullString
		if err := rows.Scan(&id, &title, &updated, &completed); err != nil {
			return nil, err
		}
		since := parseTime(updated)
		if completed.Valid {
			since = parseTime(completed.String)
		}
		key := TicketKey(id)
		items = append(items, ticketAttentionItem(key, title, acknowledgementAwaiting(key, since)))
	}
	return items, rows.Err()
}

func ticketAttentionItem(key, title string, awaiting AwaitingHuman) AttentionItem {
	return AttentionItem{
		Kind: awaiting.Kind, Ticket: key, Subject: title, Since: awaiting.Since,
		By: awaiting.By, Detail: awaiting.Detail, Commits: awaiting.Commits, Action: awaiting.Action,
	}
}
