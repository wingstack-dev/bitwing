package work

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Revision is a snapshot of a tracked text field taken just before an edit
// replaced it. A restore writes through the normal update path, which snapshots
// first, so restores are themselves undoable.
type Revision struct {
	ID        int64     `json:"id"`
	Entity    string    `json:"entity"`
	EntityKey string    `json:"entity_key"`
	Field     string    `json:"field"`
	Value     string    `json:"value"`
	CreatedAt time.Time `json:"created_at"`
}

// Autosave fires every few seconds while someone types, so edits inside this
// window coalesce into the session's first snapshot.
const revisionCoalesce = 5 * time.Minute

func (s *Store) snapshotRevision(ctx context.Context, entity, key, field, oldValue string) error {
	if oldValue == "" {
		return nil
	}
	var last string
	err := s.db.QueryRowContext(ctx,
		`SELECT created_at FROM revisions WHERE entity = ? AND entity_key = ? AND field = ?
		 ORDER BY id DESC LIMIT 1`, entity, key, field).Scan(&last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && time.Since(parseTime(last)) < revisionCoalesce {
		return nil
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO revisions (entity, entity_key, field, value, created_at) VALUES (?, ?, ?, ?, ?)`,
		entity, key, field, oldValue, now())
	return err
}

func (s *Store) ListRevisions(ctx context.Context, entity, key string) ([]Revision, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, entity, entity_key, field, value, created_at FROM revisions
		 WHERE entity = ? AND entity_key = ? ORDER BY id DESC`, entity, key)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	revs := []Revision{}
	for rows.Next() {
		var r Revision
		var created string
		if err := rows.Scan(&r.ID, &r.Entity, &r.EntityKey, &r.Field, &r.Value, &created); err != nil {
			return nil, err
		}
		r.CreatedAt = parseTime(created)
		revs = append(revs, r)
	}
	return revs, rows.Err()
}

func (s *Store) GetRevision(ctx context.Context, id int64) (Revision, error) {
	var r Revision
	var created string
	err := s.db.QueryRowContext(ctx,
		`SELECT id, entity, entity_key, field, value, created_at FROM revisions WHERE id = ?`, id).
		Scan(&r.ID, &r.Entity, &r.EntityKey, &r.Field, &r.Value, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Revision{}, fmt.Errorf("revision %d not found", id)
	}
	if err != nil {
		return Revision{}, err
	}
	r.CreatedAt = parseTime(created)
	return r, nil
}
