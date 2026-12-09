package work

import (
	"context"
	"strings"
)

// AcknowledgeDone stamps acknowledged_at on done-but-unacknowledged tickets and
// returns how many were newly acknowledged. A non-empty ids list narrows the
// sweep; empty means every done ticket awaiting a human look. It is idempotent,
// and records no event.
func (s *Store) AcknowledgeDone(ctx context.Context, ids []int64) (int, error) {
	stamp := now()
	q := `UPDATE tickets SET acknowledged_at = ?, updated_at = ? WHERE status = ? AND acknowledged_at = ''`
	args := []any{stamp, stamp, StatusDone}
	if len(ids) > 0 {
		marks := strings.Repeat("?, ", len(ids))
		q += ` AND id IN (` + marks[:len(marks)-2] + `)`
		for _, id := range ids {
			args = append(args, id)
		}
	}
	res, err := s.db.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}
