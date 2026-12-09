package work

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// ChoreRunListItem keeps history independent of prompt, report and contract size.
type ChoreRunListItem struct {
	ID          int64         `json:"id"`
	Chore       string        `json:"chore"`
	Status      string        `json:"status"`
	Holder      string        `json:"holder"`
	Schedule    ChoreSchedule `json:"schedule"`
	StartedAt   time.Time     `json:"started_at"`
	CompletedAt *time.Time    `json:"completed_at,omitempty"`
}

// ChoreRunPageFilter admits runs through Snapshot and selects a numbered page.
// Existing run completions stay visible; newly claimed runs wait for a fresh view.
type ChoreRunPageFilter struct {
	Chore       string
	Page, Limit int
	Snapshot    int64
}

type ChoreRunPage struct {
	Runs     []ChoreRunListItem `json:"runs"`
	Total    int                `json:"total"`
	Page     int                `json:"page"`
	Pages    int                `json:"pages"`
	Limit    int                `json:"limit"`
	Snapshot int64              `json:"snapshot"`
}

// PageChoreRuns counts in SQLite and reads only the visible run summaries.
func (s *Store) PageChoreRuns(ctx context.Context, f ChoreRunPageFilter) (ChoreRunPage, error) {
	out := ChoreRunPage{Runs: []ChoreRunListItem{}, Page: max(1, f.Page), Limit: f.Limit, Snapshot: f.Snapshot}
	if out.Limit == 0 {
		out.Limit = 50
	}
	if out.Limit < 1 || out.Limit > 200 {
		return out, fmt.Errorf("limit must be between 1 and 200")
	}
	if out.Snapshot < 0 {
		return out, fmt.Errorf("snapshot must be a nonnegative run ID")
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()
	where := " WHERE 1=1"
	var args []any
	if name := strings.TrimSpace(f.Chore); name != "" {
		where += " AND chore_name=?"
		args = append(args, name)
	}
	if out.Snapshot == 0 {
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(id),0) FROM chore_runs"+where, args...).Scan(&out.Snapshot); err != nil {
			return out, err
		}
	}
	where += " AND id<=?"
	args = append(args, out.Snapshot)
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM chore_runs"+where, args...).Scan(&out.Total); err != nil {
		return out, err
	}
	out.Pages = max(1, (out.Total+out.Limit-1)/out.Limit)
	out.Page = min(out.Page, out.Pages)
	args = append(args, out.Limit, (out.Page-1)*out.Limit)
	rows, err := tx.QueryContext(ctx, `SELECT id,chore_name,status,holder,
 COALESCE(json_extract(contract_json,'$.schedule.kind'),''),COALESCE(json_extract(contract_json,'$.schedule.expression'),''),started_at,COALESCE(completed_at,'')
 FROM chore_runs`+where+" ORDER BY id DESC LIMIT ? OFFSET ?", args...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var run ChoreRunListItem
		var started, completed string
		if err := rows.Scan(&run.ID, &run.Chore, &run.Status, &run.Holder, &run.Schedule.Kind, &run.Schedule.Expression, &started, &completed); err != nil {
			_ = rows.Close()
			return out, err
		}
		run.StartedAt = parseTime(started)
		run.CompletedAt = parseTimestampColumn(completed)
		out.Runs = append(out.Runs, run)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}
