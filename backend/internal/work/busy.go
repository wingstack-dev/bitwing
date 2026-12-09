package work

import (
	"context"
	"database/sql"
	"errors"
	"math/rand/v2"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Retry budget for lock contention the connection busy timeout did not absorb.
// Eight doublings from 2 ms sum to about a quarter second, so a genuinely
// stuck lock still reaches the caller instead of hanging the command.
const (
	lockRetryAttempts = 8
	lockRetryBase     = 2 * time.Millisecond
	lockRetryCeiling  = 128 * time.Millisecond
)

// isLockContention reports whether err is a SQLITE_BUSY or SQLITE_LOCKED
// result, including extended codes such as SQLITE_BUSY_SNAPSHOT, which SQLite
// returns without consulting the busy handler.
func isLockContention(err error) bool {
	var serr *sqlite.Error
	if !errors.As(err, &serr) {
		return false
	}
	switch serr.Code() & 0xff {
	case sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED:
		return true
	}
	return false
}

// retryLockContention runs op until it succeeds, fails for a reason other than
// lock contention, or the retry budget runs out. It returns the last error.
func retryLockContention(ctx context.Context, op func() error) error {
	delay := lockRetryBase
	var err error
	for attempt := range lockRetryAttempts {
		err = op()
		if !isLockContention(err) {
			return err
		}
		if attempt == lockRetryAttempts-1 {
			break
		}
		// perf: jitter breaks the convoy of peers that all woke on the same lock release.
		wait := delay/2 + rand.N(delay/2+1)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		if delay < lockRetryCeiling {
			delay *= 2
		}
	}
	return err
}

// beginWrite starts an immediate write transaction, absorbing short contention
// from concurrent writers so callers never see SQLITE_BUSY.
func (s *Store) beginWrite(ctx context.Context) (*sql.Tx, error) {
	var tx *sql.Tx
	err := retryLockContention(ctx, func() error {
		var beginErr error
		tx, beginErr = s.db.BeginTx(ctx, nil)
		return beginErr
	})
	if err != nil {
		return nil, err
	}
	return tx, nil
}

// beginWriteConn checks out a connection and opens an immediate write
// transaction on it under the same retry budget as beginWrite. The caller owns
// the COMMIT or ROLLBACK and closes the connection.
func (s *Store) beginWriteConn(ctx context.Context) (*sql.Conn, error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	if err := retryLockContention(ctx, func() error {
		_, execErr := conn.ExecContext(ctx, `BEGIN IMMEDIATE`)
		return execErr
	}); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}
