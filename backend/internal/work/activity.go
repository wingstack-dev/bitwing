package work

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	ActivityConfig   = "config"
	ActivityFix      = "fix"
	ActivityStandard = "standard"
	ActivityNote     = "note"
	ActivityOther    = "other"
)

var ActivityKinds = []string{ActivityConfig, ActivityFix, ActivityStandard, ActivityNote, ActivityOther}

const activityMessageMaxLines = 10

const (
	ActivitySourceAction = "activity"
	ActivitySourceEvent  = "event"
)

var lifecycleEventKinds = []string{EventGroup}

type Activity struct {
	ID        int64     `json:"-"`
	Key       string    `json:"id"`
	Message   string    `json:"message"`
	Kind      string    `json:"kind"`
	Actor     string    `json:"actor,omitempty"`
	Ticket    string    `json:"ticket,omitempty"`
	Group     string    `json:"group,omitempty"`
	Commit    string    `json:"commit,omitempty"`
	Standard  string    `json:"standard,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

func ActivityKey(id int64) string { return fmt.Sprintf("A-%d", id) }

func ParseActivityKey(value string) (int64, error) {
	trimmed := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(value)), "A-")
	id, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("invalid activity id %q: expected A-<n> or <n>", value)
	}
	return id, nil
}

type ActivityEntry struct {
	Source string    `json:"source"`
	Kind   string    `json:"kind"`
	At     time.Time `json:"at"`
	Actor  string    `json:"actor,omitempty"`
	Ticket string    `json:"ticket,omitempty"`

	Activity *Activity    `json:"activity,omitempty"`
	Event    *TicketEvent `json:"event,omitempty"`
}

func countLines(value string) int {
	value = strings.TrimRight(value, "\n")
	if value == "" {
		return 0
	}
	return strings.Count(value, "\n") + 1
}

func normalizeActivity(activity Activity) (Activity, error) {
	activity.Message = strings.TrimSpace(activity.Message)
	if activity.Message == "" {
		return Activity{}, errors.New("activity message is required")
	}
	if lines := countLines(activity.Message); lines > activityMessageMaxLines {
		return Activity{}, fmt.Errorf("activity message is %d lines; the cap is %d", lines, activityMessageMaxLines)
	}
	activity.Kind = strings.ToLower(strings.TrimSpace(activity.Kind))
	if activity.Kind == "" {
		activity.Kind = ActivityOther
	}
	if err := validateOneOf("activity kind", activity.Kind, ActivityKinds); err != nil {
		return Activity{}, err
	}
	return activity, nil
}

func (s *Store) RecordActivity(ctx context.Context, activity Activity) (Activity, error) {
	activity, err := normalizeActivity(activity)
	if err != nil {
		return Activity{}, err
	}
	if activity.Ticket != "" {
		id, err := ParseTicketKey(activity.Ticket)
		if err != nil {
			return Activity{}, err
		}
		if _, err := s.GetTicket(ctx, id); err != nil {
			return Activity{}, err
		}
		activity.Ticket = TicketKey(id)
	}
	result, err := s.db.ExecContext(ctx,
		`INSERT INTO activities (message, kind, actor, ticket, grp, commit_sha, standard, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		activity.Message, activity.Kind, activity.Actor, activity.Ticket, activity.Group,
		activity.Commit, activity.Standard, now())
	if err != nil {
		return Activity{}, fmt.Errorf("record activity: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return Activity{}, err
	}
	return s.GetActivity(ctx, id)
}

func (s *Store) GetActivity(ctx context.Context, id int64) (Activity, error) {
	return scanActivityRow(s.db.QueryRowContext(ctx,
		`SELECT id, message, kind, actor, ticket, grp, commit_sha, standard, created_at
		 FROM activities WHERE id = ?`, id), id)
}

func scanActivityRow(row rowScanner, id int64) (Activity, error) {
	var activity Activity
	var created string
	err := row.Scan(&activity.ID, &activity.Message, &activity.Kind, &activity.Actor,
		&activity.Ticket, &activity.Group, &activity.Commit, &activity.Standard, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Activity{}, fmt.Errorf("activity %s not found", ActivityKey(id))
	}
	if err != nil {
		return Activity{}, err
	}
	activity.Key = ActivityKey(activity.ID)
	activity.CreatedAt = parseTime(created)
	return activity, nil
}

type ActivityFilter struct {
	Kind   string
	Actor  string
	Ticket string
	Query  string
	Since  *time.Time
	Limit  int
}

func (s *Store) ActivityLog(ctx context.Context, filter ActivityFilter) ([]ActivityEntry, error) {
	activities, err := s.listActivities(ctx, filter)
	if err != nil {
		return nil, err
	}
	events, err := s.lifecycleEvents(ctx, filter)
	if err != nil {
		return nil, err
	}
	entries := make([]ActivityEntry, 0, len(activities)+len(events))
	for i := range activities {
		entries = append(entries, ActivityEntry{
			Source: ActivitySourceAction, Kind: activities[i].Kind, At: activities[i].CreatedAt,
			Actor: activities[i].Actor, Ticket: activities[i].Ticket, Activity: &activities[i],
		})
	}
	for i := range events {
		entries = append(entries, ActivityEntry{
			Source: ActivitySourceEvent, Kind: events[i].Kind, At: events[i].CreatedAt,
			Actor: events[i].Actor, Ticket: events[i].TicketKey, Event: &events[i],
		})
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].At.After(entries[j].At) })
	if filter.Limit > 0 && len(entries) > filter.Limit {
		entries = entries[:filter.Limit]
	}
	return entries, nil
}

func (s *Store) listActivities(ctx context.Context, filter ActivityFilter) ([]Activity, error) {
	query := `SELECT id, message, kind, actor, ticket, grp, commit_sha, standard, created_at FROM activities`
	conditions, args := activityConds(filter, "kind", "actor", "ticket")
	for term := range strings.FieldsSeq(filter.Query) {
		negate := len(term) > 1 && strings.HasPrefix(term, "-")
		term = strings.TrimPrefix(term, "-")
		condition := `(message LIKE ? ESCAPE '\' OR ticket LIKE ? ESCAPE '\')`
		if negate {
			condition = `NOT ` + condition
		}
		conditions = append(conditions, condition)
		pattern := "%" + escapeLike(term) + "%"
		args = append(args, pattern, pattern)
	}
	if len(conditions) > 0 {
		query += ` WHERE ` + strings.Join(conditions, ` AND `)
	}
	query += ` ORDER BY id DESC`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var activities []Activity
	for rows.Next() {
		activity, err := scanActivityRow(rows, 0)
		if err != nil {
			return nil, err
		}
		activities = append(activities, activity)
	}
	return activities, rows.Err()
}

func (s *Store) lifecycleEvents(ctx context.Context, filter ActivityFilter) ([]TicketEvent, error) {
	kinds := lifecycleEventKinds
	if filter.Kind != "" {
		kinds = nil
		for _, want := range splitCSV(filter.Kind) {
			for _, kind := range lifecycleEventKinds {
				if strings.EqualFold(want, kind) {
					kinds = append(kinds, kind)
				}
			}
		}
		if len(kinds) == 0 {
			return nil, nil
		}
	}
	marks := strings.Repeat("?, ", len(kinds))
	conditions := []string{`kind IN (` + marks[:len(marks)-2] + `)`}
	args := make([]any, 0, len(kinds)+3)
	for _, kind := range kinds {
		args = append(args, kind)
	}
	if filter.Actor != "" {
		conditions = append(conditions, `actor = ?`)
		args = append(args, filter.Actor)
	}
	if filter.Ticket != "" {
		id, err := ParseTicketKey(filter.Ticket)
		if err != nil {
			return nil, err
		}
		conditions = append(conditions, `ticket_id = ?`)
		args = append(args, id)
	}
	if filter.Since != nil {
		conditions = append(conditions, `created_at >= ?`)
		args = append(args, filter.Since.UTC().Format(time.RFC3339))
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, ticket_id, kind, from_value, to_value, actor, created_at
		 FROM ticket_events WHERE `+strings.Join(conditions, ` AND `)+` ORDER BY id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var events []TicketEvent
	for rows.Next() {
		var event TicketEvent
		var ticketID int64
		var created string
		if err := rows.Scan(&event.ID, &ticketID, &event.Kind, &event.From, &event.To, &event.Actor, &created); err != nil {
			return nil, err
		}
		event.TicketKey = TicketKey(ticketID)
		event.CreatedAt = parseTime(created)
		events = append(events, event)
	}
	return events, rows.Err()
}

func activityConds(filter ActivityFilter, kindCol, actorCol, ticketCol string) ([]string, []any) {
	var conditions []string
	var args []any
	if values := splitCSV(filter.Kind); len(values) > 0 {
		marks := strings.Repeat("?, ", len(values))
		conditions = append(conditions, kindCol+` IN (`+marks[:len(marks)-2]+`)`)
		for _, value := range values {
			args = append(args, strings.ToLower(value))
		}
	}
	if filter.Actor != "" {
		conditions = append(conditions, actorCol+` = ?`)
		args = append(args, filter.Actor)
	}
	if filter.Ticket != "" {
		if id, err := ParseTicketKey(filter.Ticket); err == nil {
			conditions = append(conditions, ticketCol+` = ?`)
			args = append(args, TicketKey(id))
		}
	}
	if filter.Since != nil {
		conditions = append(conditions, `created_at >= ?`)
		args = append(args, filter.Since.UTC().Format(time.RFC3339))
	}
	return conditions, args
}

func (s *Store) ActivitiesForTicket(ctx context.Context, ticketID int64) ([]Activity, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, message, kind, actor, ticket, grp, commit_sha, standard, created_at
		 FROM activities WHERE ticket = ? ORDER BY id ASC`, TicketKey(ticketID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var activities []Activity
	for rows.Next() {
		activity, err := scanActivityRow(rows, 0)
		if err != nil {
			return nil, err
		}
		activities = append(activities, activity)
	}
	return activities, rows.Err()
}
