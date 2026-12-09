package work

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/backup"
)

const keyPrefixSetting = "key_prefix"

// statusRecarveBackfill marks the one-shot status re-carve as run.
// Its key name predates the two-party turn model; renaming it re-runs the backfill.
const statusRecarveBackfill = "status_recarved_to_turn_model"

// turnTwoPartyBackfill marks the one-shot collapse onto the two-party turn column,
// which must happen before the columns behind it are dropped.
const turnTwoPartyBackfill = "turn_collapsed_to_two_party"

// KeyPrefix returns this database's ticket key prefix, or DefaultKeyPrefix when unset.
func (s *Store) KeyPrefix(ctx context.Context) (string, error) {
	v, err := s.getSetting(ctx, keyPrefixSetting)
	if err != nil {
		return "", err
	}
	if v == "" {
		return DefaultKeyPrefix, nil
	}
	return v, nil
}

// SetKeyPrefix persists the prefix and activates it for the running process, returning
// the normalized form. It renames the namespace only: BW-<n> becomes PAY-<n> and still
// resolves to the same ticket.
func (s *Store) SetKeyPrefix(ctx context.Context, prefix string) (string, error) {
	p, err := ValidateKeyPrefix(prefix)
	if err != nil {
		return "", err
	}
	if err := s.setSetting(ctx, keyPrefixSetting, p); err != nil {
		return "", err
	}
	SetActiveKeyPrefix(p)
	return p, nil
}

// activateKeyPrefix is called once by Open, after migration.
func (s *Store) activateKeyPrefix(ctx context.Context) error {
	p, err := s.KeyPrefix(ctx)
	if err != nil {
		return err
	}
	SetActiveKeyPrefix(p)
	return nil
}

func (s *Store) getSetting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read setting %s: %w", key, err)
	}
	return v, nil
}

func (s *Store) setSetting(ctx context.Context, key, value string) error {
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO settings (key, value) VALUES (?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value); err != nil {
		return fmt.Errorf("write setting %s: %w", key, err)
	}
	return nil
}

// LedgerHold reads the hold marker the backup verbs maintain: which machine
// may write this ledger, so the dashboard can say where it lives.
func (s *Store) LedgerHold(ctx context.Context) (backup.Hold, error) {
	var h backup.Hold
	var err error
	if h.State, err = s.getSetting(ctx, backup.HoldStateKey); err != nil {
		return h, err
	}
	if h.Holder, err = s.getSetting(ctx, backup.HoldHolderKey); err != nil {
		return h, err
	}
	since, err := s.getSetting(ctx, backup.HoldSinceKey)
	if err != nil {
		return h, err
	}
	if t, perr := time.Parse(time.RFC3339, since); perr == nil {
		h.Since = t
	}
	return h, nil
}
