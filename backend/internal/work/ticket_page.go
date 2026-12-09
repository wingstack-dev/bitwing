package work

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"modernc.org/sqlite"
)

const TicketPageSize = 50

// TicketPageFilter selects a bounded summary page. Snapshot freezes admission of
// newer ticket IDs across page links; edits to existing tickets remain visible.
type TicketPageFilter struct {
	Snooze                           SnoozeFilter
	Selection                        map[string]string
	Query                            string
	All, GroupBy, Overdue, Escalated bool
	DueWithin                        *int
	CreatedAfter, UpdatedAfter       time.Time
	Page, Limit                      int
	Snapshot                         int64
}

type TicketFacetOption struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}
type TicketFacet struct {
	Key     string              `json:"key"`
	Label   string              `json:"label"`
	Options []TicketFacetOption `json:"options"`
}

// TicketPage contains summaries and counts over the full filtered result.
type TicketPage struct {
	Tickets     []Ticket       `json:"tickets"`
	Facets      []TicketFacet  `json:"facets"`
	Total       int            `json:"total"`
	Matched     int            `json:"matched"`
	Page        int            `json:"page"`
	Pages       int            `json:"pages"`
	Limit       int            `json:"limit"`
	Snapshot    int64          `json:"snapshot"`
	GroupCounts map[string]int `json:"groupCounts"`
}

var ticketFacets = []struct{ key, label, expr string }{
	{"status", "STATUS", "t.status"},
	{"priority", "PRIORITY", "t.priority"},
	{"effort", "EFFORT", "t.effort"},
	{"turn", "TURN", "CASE WHEN t.turn='' THEN 'none' ELSE t.turn END"},
	{"group", "GROUP", "CASE WHEN t.group_id IS NULL THEN '' ELSE 'G-'||t.group_id END"},
	{"repo", "REPO", "t.repo"},
	{"label", "LABEL", ""},
	{"ack", "ACKNOWLEDGED", "CASE WHEN t.acknowledged_at='' THEN 'unacknowledged' ELSE 'acknowledged' END"},
}

func init() {
	// bug: SQLite's built-in lower() only folds ASCII; note searches also contain Unicode.
	sqlite.MustRegisterDeterministicScalarFunction("bitwing_lower", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		value, _ := args[0].(string)
		return strings.ToLower(value), nil
	})
}

type ticketWhere struct {
	terms []string
	args  []any
}

func (w *ticketWhere) add(term string, args ...any) {
	w.terms = append(w.terms, term)
	w.args = append(w.args, args...)
}
func (w ticketWhere) sql() string { return " WHERE " + strings.Join(w.terms, " AND ") }
func placeholders(n int) string   { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

func selectionParts(raw string) (include, exclude []string) {
	for _, value := range strings.Split(raw, ",") {
		if value == "" {
			continue
		}
		if strings.HasPrefix(value, "-") && len(value) > 1 {
			exclude = append(exclude, value[1:])
		} else {
			include = append(include, value)
		}
	}
	return include, exclude
}

func addTicketSelection(w *ticketWhere, expr, raw string, label bool) {
	include, exclude := selectionParts(raw)
	for i, values := range [][]string{include, exclude} {
		if len(values) == 0 {
			continue
		}
		term := expr + " IN (" + placeholders(len(values)) + ")"
		if label {
			term = "EXISTS (SELECT 1 FROM ticket_labels tl WHERE tl.ticket_id=t.id AND tl.label IN (" + placeholders(len(values)) + "))"
		}
		if i == 1 {
			term = "NOT (" + term + ")"
		}
		args := make([]any, len(values))
		for j, v := range values {
			args[j] = v
		}
		w.add(term, args...)
	}
}

func pageWorkflows(ctx context.Context, tx *sql.Tx) (map[string]WorkflowDefinition, error) {
	rows, err := tx.QueryContext(ctx, "SELECT definition_json FROM workflow_versions")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	defs := map[string]WorkflowDefinition{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var def WorkflowDefinition
		if err := json.Unmarshal([]byte(raw), &def); err != nil {
			return nil, err
		}
		defs[workflowCacheKey(def.Key, def.Version)] = def
	}
	return defs, rows.Err()
}

// ListTicketPage filters and counts in SQLite and hydrates only the requested
// summaries. Counts and rows share one read transaction.
func (s *Store) ListTicketPage(ctx context.Context, f TicketPageFilter) (TicketPage, error) {
	out := TicketPage{Tickets: []Ticket{}, Facets: []TicketFacet{}, GroupCounts: map[string]int{}, Page: f.Page, Limit: f.Limit}
	if out.Limit == 0 {
		out.Limit = TicketPageSize
	}
	if out.Limit < 1 || out.Limit > 200 {
		return out, fmt.Errorf("limit must be between 1 and 200")
	}
	if out.Page < 1 {
		out.Page = 1
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()
	defs, err := pageWorkflows(ctx, tx)
	if err != nil {
		return out, err
	}
	out.Snapshot = f.Snapshot
	if out.Snapshot == 0 {
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(id),0) FROM tickets").Scan(&out.Snapshot); err != nil {
			return out, err
		}
	}
	at := time.Now()
	condition, snoozeArgs, err := ticketSnoozePredicate(f.Snooze, at)
	if err != nil {
		return out, err
	}
	base := ticketWhere{}
	base.add(condition, snoozeArgs...)
	base.add("t.id<=?", out.Snapshot)
	if f.Overdue {
		base.add("t.due_at!='' AND t.due_at<?", at.UTC().Format(DateLayout))
	}
	if f.DueWithin != nil {
		base.add("t.due_at!='' AND t.due_at<=?", at.UTC().AddDate(0, 0, *f.DueWithin).Format(DateLayout))
	}
	if f.Escalated {
		base.add("EXISTS (SELECT 1 FROM escalations e WHERE e.ticket_id=t.id AND e.status=?)", EscalationOpen)
	}
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM tickets t"+base.sql(), base.args...).Scan(&out.Total); err != nil {
		return out, err
	}
	if err := out.loadFacets(ctx, tx, base); err != nil {
		return out, err
	}
	matched := ticketPageWhere(base, f, defs)
	rows, err := tx.QueryContext(ctx, "SELECT COALESCE('G-'||t.group_id,''),COUNT(*) FROM tickets t"+matched.sql()+" GROUP BY t.group_id", matched.args...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var group string
		var count int
		if err := rows.Scan(&group, &count); err != nil {
			_ = rows.Close()
			return out, err
		}
		out.GroupCounts[group] = count
		out.Matched += count
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return out, err
	}
	out.Pages = max(1, (out.Matched+out.Limit-1)/out.Limit)
	out.Page = min(out.Page, out.Pages)
	order := "t.id DESC"
	if f.GroupBy {
		order = "t.group_id IS NULL,t.group_id," + order
	}
	columns := strings.Replace(ticketColumns, "t.body", "''", 1)
	args := append(append([]any(nil), matched.args...), out.Limit, (out.Page-1)*out.Limit)
	rows, err = tx.QueryContext(ctx, "SELECT "+columns+" FROM tickets t"+matched.sql()+" ORDER BY "+order+" LIMIT ? OFFSET ?", args...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		ticket, err := scanTicketAt(rows, at)
		if err != nil {
			_ = rows.Close()
			return out, err
		}
		def := defs[workflowCacheKey(ticket.WorkflowKey, ticket.WorkflowVersion)]
		state, ok := workflowState(def, ticket.WorkflowState)
		if !ok {
			_ = rows.Close()
			return out, fmt.Errorf("%s pins unknown workflow state %q", ticket.Key, ticket.WorkflowState)
		}
		ticket.WorkflowMeta = &state
		out.Tickets = append(out.Tickets, ticket)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return out, err
	}
	if len(out.Tickets) > 0 {
		ids := make([]any, len(out.Tickets))
		byID := map[int64]int{}
		for i, ticket := range out.Tickets {
			ids[i] = ticket.ID
			byID[ticket.ID] = i
		}
		rows, err = tx.QueryContext(ctx, "SELECT ticket_id,label FROM ticket_labels WHERE ticket_id IN ("+placeholders(len(ids))+") ORDER BY ticket_id,label", ids...)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var id int64
			var label string
			if err := rows.Scan(&id, &label); err != nil {
				_ = rows.Close()
				return out, err
			}
			i := byID[id]
			out.Tickets[i].Labels = append(out.Tickets[i].Labels, label)
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return out, err
		}
	}
	return out, tx.Commit()
}

func (out *TicketPage) loadFacets(ctx context.Context, tx *sql.Tx, base ticketWhere) error {
	for _, facet := range ticketFacets {
		expr, from := facet.expr, "tickets t"
		if facet.key == "label" {
			expr = "tl.label"
			from += " JOIN ticket_labels tl ON tl.ticket_id=t.id"
		}
		rows, err := tx.QueryContext(ctx, "SELECT "+expr+",COUNT(*) FROM "+from+base.sql()+" GROUP BY "+expr+" ORDER BY "+expr, base.args...)
		if err != nil {
			return err
		}
		field := TicketFacet{Key: facet.key, Label: facet.label, Options: []TicketFacetOption{}}
		for rows.Next() {
			var opt TicketFacetOption
			if err := rows.Scan(&opt.Value, &opt.Count); err != nil {
				_ = rows.Close()
				return err
			}
			if opt.Value != "" {
				field.Options = append(field.Options, opt)
			}
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return err
		}
		order := map[string]int{}
		if facet.key == "status" {
			for i, v := range []string{"triage", "ready", "in_flight", "done", "cancelled"} {
				order[v] = i + 1
			}
		}
		if facet.key == "turn" {
			for i, v := range []string{"agent", "owner", "none"} {
				order[v] = i + 1
			}
		}
		if len(order) > 0 {
			sort.SliceStable(field.Options, func(i, j int) bool {
				a, b := order[field.Options[i].Value], order[field.Options[j].Value]
				if a == 0 {
					return false
				}
				if b == 0 {
					return true
				}
				return a < b
			})
		}
		out.Facets = append(out.Facets, field)
	}
	return nil
}

func ticketPageWhere(base ticketWhere, f TicketPageFilter, defs map[string]WorkflowDefinition) ticketWhere {
	matched := ticketWhere{terms: append([]string(nil), base.terms...), args: append([]any(nil), base.args...)}
	includes, _ := selectionParts(f.Selection["status"])
	if !f.All && len(includes) == 0 {
		for _, def := range defs {
			var terminal []string
			for _, st := range def.States {
				if st.Terminal {
					terminal = append(terminal, st.Name)
				}
			}
			if len(terminal) == 0 {
				continue
			}
			args := []any{def.Key, def.Version}
			for _, v := range terminal {
				args = append(args, v)
			}
			matched.add("NOT (t.workflow_key=? AND t.workflow_version=? AND t.workflow_state IN ("+placeholders(len(terminal))+"))", args...)
		}
	}
	for _, facet := range ticketFacets {
		addTicketSelection(&matched, facet.expr, f.Selection[facet.key], facet.key == "label")
	}
	for _, date := range []struct {
		col   string
		after time.Time
	}{{"created_at", f.CreatedAfter}, {"updated_at", f.UpdatedAfter}} {
		if !date.after.IsZero() {
			matched.add("julianday(t."+date.col+")>=julianday(?)", date.after.UTC().Format(time.RFC3339Nano))
		}
	}
	for _, raw := range strings.Fields(f.Query) {
		negative := strings.HasPrefix(raw, "-") && len(raw) > 1
		term := raw
		if negative {
			term = raw[1:]
		}
		cond := `instr(bitwing_lower(?||'-'||t.id||' '||t.title||' '||t.body||' '||t.repo||' '||COALESCE((SELECT group_concat(label,' ') FROM (SELECT label FROM ticket_labels WHERE ticket_id=t.id ORDER BY label)),'')),?)>0`
		if negative {
			cond = "NOT (" + cond + ")"
		}
		matched.add(cond, ActiveKeyPrefix(), strings.ToLower(term))
	}
	return matched
}
