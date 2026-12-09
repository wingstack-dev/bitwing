package work

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	EventSnooze      = "snooze"
	snoozeTimeLayout = "2006-01-02T15:04:05.000000000Z"
)

type SnoozeFilter string

const (
	SnoozeActive SnoozeFilter = "active"
	SnoozeAll    SnoozeFilter = "all"
	SnoozeOnly   SnoozeFilter = "snoozed"
)

// SnoozeUpdate sets an own wake instant; nil wakes only this record.
type SnoozeUpdate struct {
	Until *time.Time `json:"until"`
	Actor string     `json:"actor,omitempty"`
}

// GroupFilter selects visible root trees without changing member completion.
type GroupFilter struct {
	IncludeCancelled bool
	Snooze           SnoozeFilter
}

// ParseSnoozeUntil interprets a date at local midnight or accepts an explicit timestamp.
func ParseSnoozeUntil(raw string, location *time.Location) (time.Time, error) {
	if location == nil {
		location = time.Local
	}
	if len(raw) == 10 {
		at, err := time.ParseInLocation(DateLayout, raw, location)
		if err != nil {
			return time.Time{}, fmt.Errorf("invalid snooze date: %w", err)
		}
		return at.UTC(), nil
	}
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, errors.New("snooze until must be YYYY-MM-DD or RFC3339")
	}
	return at.UTC(), nil
}

// ValidateSnoozeFilter accepts the active default and explicit visibility modes.
func ValidateSnoozeFilter(filter SnoozeFilter) error {
	if filter == "" || filter == SnoozeActive || filter == SnoozeAll || filter == SnoozeOnly {
		return nil
	}
	return fmt.Errorf("invalid snooze filter %q: expected active, all, or snoozed", filter)
}

func snoozeDate(until *time.Time) any {
	if until == nil {
		return nil
	}
	return until.UTC().Format(snoozeTimeLayout)
}

func snoozeEventDate(until *time.Time) string {
	if until == nil {
		return ""
	}
	return until.UTC().Format(snoozeTimeLayout)
}

func futureSnooze(raw sql.NullString, at time.Time) *time.Time {
	if !raw.Valid {
		return nil
	}
	until := parseTime(raw.String)
	if !until.After(at) {
		return nil
	}
	return &until
}

func (s *Store) migrateSnooze(ctx context.Context) error {
	for _, table := range []string{"tickets", "groups"} {
		if _, err := s.db.ExecContext(ctx, `ALTER TABLE `+table+` ADD COLUMN snoozed_until TEXT`); err != nil && !strings.Contains(err.Error(), "duplicate column name") {
			return err
		}
	}
	for _, q := range []string{
		`CREATE VIEW IF NOT EXISTS group_snooze_dates AS WITH RECURSIVE inherited(id,effective_until,source_id) AS (
 SELECT id,snoozed_until,CASE WHEN snoozed_until IS NOT NULL THEN id END FROM groups WHERE parent_id IS NULL
 UNION ALL SELECT g.id,
 CASE WHEN COALESCE(g.snoozed_until,'')>=COALESCE(p.effective_until,'') THEN g.snoozed_until ELSE p.effective_until END,
 CASE WHEN COALESCE(g.snoozed_until,'')>=COALESCE(p.effective_until,'') THEN CASE WHEN g.snoozed_until IS NOT NULL THEN g.id END ELSE p.source_id END
 FROM groups g JOIN inherited p ON g.parent_id=p.id)
 SELECT id,effective_until,source_id FROM inherited`,
		`CREATE VIEW IF NOT EXISTS ticket_snooze_dates AS SELECT t.id,
 CASE WHEN COALESCE(t.snoozed_until,'')>=COALESCE(g.effective_until,'') THEN t.snoozed_until ELSE g.effective_until END AS effective_until,
 CASE WHEN COALESCE(t.snoozed_until,'')>=COALESCE(g.effective_until,'') THEN NULL ELSE g.source_id END AS source_id
 FROM tickets t LEFT JOIN group_snooze_dates g ON g.id=t.group_id`,
	} {
		if _, err := s.db.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

const ticketSnoozeColumns = `t.snoozed_until, (SELECT effective_until FROM ticket_snooze_dates WHERE id=t.id), (SELECT source_id FROM ticket_snooze_dates WHERE id=t.id)`

func ticketSnoozePredicate(filter SnoozeFilter, at time.Time) (string, []any, error) {
	if err := ValidateSnoozeFilter(filter); err != nil {
		return "", nil, err
	}
	if filter == SnoozeAll {
		return "1=1", nil, nil
	}
	condition := `EXISTS(SELECT 1 FROM ticket_snooze_dates sd WHERE sd.id=t.id AND sd.effective_until>?)`
	if filter != SnoozeOnly {
		condition = "NOT " + condition
	}
	return condition, []any{at.UTC().Format(snoozeTimeLayout)}, nil
}

// SnoozeTicket records a timed deferral without changing due dates or membership.
func (s *Store) SnoozeTicket(ctx context.Context, id int64, input SnoozeUpdate) (Ticket, error) {
	if input.Until != nil && !input.Until.After(time.Now()) {
		return Ticket{}, errors.New("snooze until must be in the future")
	}
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return Ticket{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var status, key, state, turn string
	var version int
	var previous sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT status,workflow_key,workflow_version,workflow_state,turn,snoozed_until FROM tickets WHERE id=?`, id).Scan(&status, &key, &version, &state, &turn, &previous)
	if errors.Is(err, sql.ErrNoRows) {
		return Ticket{}, fmt.Errorf("ticket %s %w", TicketKey(id), ErrTicketNotFound)
	}
	if err != nil {
		return Ticket{}, err
	}
	stamp := now()
	if input.Until != nil {
		if key != DefaultWorkflowKey || version != DefaultWorkflowVersion {
			var raw string
			if err := tx.QueryRowContext(ctx, `SELECT definition_json FROM workflow_versions WHERE workflow_key=? AND version=?`, key, version).Scan(&raw); err != nil {
				return Ticket{}, err
			}
			var def WorkflowDefinition
			if err := json.Unmarshal([]byte(raw), &def); err != nil {
				return Ticket{}, err
			}
			meta, ok := workflowState(def, state)
			if !ok || meta.Terminal || meta.Queue != "" {
				return Ticket{}, fmt.Errorf("%s requires an explicit legal workflow transition to a nonterminal unqueued state before snoozing", TicketKey(id))
			}
		} else {
			turn = TurnAgent
			var audience string
			err := tx.QueryRowContext(ctx, `SELECT audience FROM escalations WHERE ticket_id=? AND status=? ORDER BY id DESC LIMIT 1`, id, EscalationOpen).Scan(&audience)
			if err == nil {
				turn = NormalizeTurn((Escalation{Audience: audience}).EffectiveAudience())
			} else if !errors.Is(err, sql.ErrNoRows) {
				return Ticket{}, err
			}
			var blocked bool
			err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ticket_links l JOIN tickets b ON b.id=l.from_id WHERE l.to_id=? AND l.type=? AND NOT EXISTS(SELECT 1 FROM workflow_versions w,json_each(w.definition_json,'$.states') st WHERE w.workflow_key=b.workflow_key AND w.version=b.workflow_version AND json_extract(st.value,'$.name')=b.workflow_state AND json_extract(st.value,'$.terminal')=1))`, id, LinkBlocks).Scan(&blocked)
			if err != nil {
				return Ticket{}, err
			}
			if blocked {
				turn = TurnNone
			}
			if _, err := tx.ExecContext(ctx, `UPDATE tickets SET status=?,workflow_state=?,rank=NULL,defer_reason='',cancel_reason='',turn=? WHERE id=?`, StatusTriage, StatusTriage, turn, id); err != nil {
				return Ticket{}, err
			}
			if status != StatusTriage {
				if err := recordEventWith(ctx, tx, id, EventStatus, status, StatusTriage, input.Actor, ""); err != nil {
					return Ticket{}, err
				}
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tickets SET snoozed_until=?,updated_at=? WHERE id=?`, snoozeDate(input.Until), stamp, id); err != nil {
		return Ticket{}, err
	}
	if err := recordEventWith(ctx, tx, id, EventSnooze, previous.String, snoozeEventDate(input.Until), input.Actor, ""); err != nil {
		return Ticket{}, err
	}
	if err := tx.Commit(); err != nil {
		return Ticket{}, err
	}
	if input.Until != nil && (status == StatusDone || status == StatusCancelled) && key == DefaultWorkflowKey && version == DefaultWorkflowVersion {
		dependents, err := s.Blocks(ctx, id)
		if err != nil {
			return Ticket{}, err
		}
		for _, dependent := range dependents {
			if err := s.rederiveTurn(ctx, dependent.ID); err != nil {
				return Ticket{}, err
			}
		}
	}
	return s.GetTicket(ctx, id)
}

// SnoozeGroup quiets a subtree while preserving descendant states and dates.
func (s *Store) SnoozeGroup(ctx context.Context, id int64, input SnoozeUpdate) (Group, error) {
	if input.Until != nil && !input.Until.After(time.Now()) {
		return Group{}, errors.New("snooze until must be in the future")
	}
	query := `UPDATE groups SET snoozed_until=?,updated_at=?`
	args := []any{snoozeDate(input.Until), now()}
	if input.Until != nil {
		query += `,status=?`
		args = append(args, GroupTriage)
	}
	query += ` WHERE id=?`
	args = append(args, id)
	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return Group{}, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return Group{}, err
	}
	if n == 0 {
		return Group{}, fmt.Errorf("group %s %w", GroupKey(id), ErrGroupNotFound)
	}
	return s.GetGroup(ctx, id)
}

type snoozeWriter interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func clearTicketSnoozeWith(ctx context.Context, writer snoozeWriter, id int64, actor string) error {
	var previous sql.NullString
	if err := writer.QueryRowContext(ctx, `SELECT snoozed_until FROM tickets WHERE id=?`, id).Scan(&previous); err != nil {
		return err
	}
	if !previous.Valid {
		return nil
	}
	if _, err := writer.ExecContext(ctx, `UPDATE tickets SET snoozed_until=NULL WHERE id=?`, id); err != nil {
		return err
	}
	return recordEventWith(ctx, writer, id, EventSnooze, previous.String, "", actor, "")
}

func activeTicketSnoozeSQL() string {
	condition, _, _ := ticketSnoozePredicate(SnoozeActive, time.Time{})
	return condition
}
