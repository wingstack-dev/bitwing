// Package backup snapshots the central SQLite database to a local directory and
// restores from a snapshot. VACUUM INTO produces a consistent copy while the
// database is live under WAL, so a running server never stops for a backup.
package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/sqlitepath"

	_ "modernc.org/sqlite"
)

// namePrefix and nameSuffix bracket the UTC timestamp in a snapshot filename,
// e.g. bitwing-20260611T233500Z.db.
const (
	namePrefix = "bitwing-"
	nameSuffix = ".db"
	timeLayout = "20060102T150405Z"
)

// Snapshot describes one backup file on disk.
type Snapshot struct {
	Path      string    `json:"path"`
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"created_at"`
}

// DirForDatabase returns the database's snapshot directory without creating it.
// The primary ledger keeps ~/.bitwing/backups; other files use <database>.backups.
func DirForDatabase(dbPath string) (string, error) {
	path, primary, err := databasePaths(dbPath)
	if err != nil {
		return "", err
	}
	if path == primary {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, ".bitwing", "backups"), nil
	}
	return path + ".backups", nil
}

// IsPrimaryDatabase reports whether dbPath resolves to the HOME ledger.
// BITWING_DB selects a file, not a second owner of the configured offsite alias.
func IsPrimaryDatabase(dbPath string) (bool, error) {
	path, primary, err := databasePaths(dbPath)
	return path == primary, err
}

func databasePaths(dbPath string) (path, primary string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", fmt.Errorf("get home dir: %w", err)
	}
	path, err = resolvedPath(dbPath)
	if err != nil {
		return "", "", err
	}
	primary, err = resolvedPath(filepath.Join(home, ".bitwing", "bitwing.db"))
	return path, primary, err
}

func resolvedPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err == nil {
		return resolved, nil
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	if info, statErr := os.Lstat(abs); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", err
	}
	parent := filepath.Dir(abs)
	if parent == abs {
		return "", err
	}
	resolved, err = resolvedPath(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolved, filepath.Base(abs)), nil
}

// uniqueDest returns a snapshot path in dir that does not yet exist:
// same-second repeats gain a counter suffix, because VACUUM INTO refuses to
// overwrite an existing file.
func uniqueDest(dir string, t time.Time) string {
	base := namePrefix + t.UTC().Format(timeLayout)
	dest := filepath.Join(dir, base+nameSuffix)
	for i := 1; ; i++ {
		if _, err := os.Stat(dest); os.IsNotExist(err) {
			return dest
		}
		dest = filepath.Join(dir, fmt.Sprintf("%s-%d%s", base, i, nameSuffix))
	}
}

// Run writes a snapshot of the database at dbPath into dir, then prunes the
// directory to at most the keep newest snapshots (keep <= 0 disables pruning).
func Run(ctx context.Context, dbPath, dir string, keep int) (Snapshot, error) {
	if _, err := os.Stat(dbPath); err != nil {
		return Snapshot{}, fmt.Errorf("database not found at %s: %w", dbPath, err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Snapshot{}, fmt.Errorf("create backups dir: %w", err)
	}

	now := time.Now().UTC()
	dest := uniqueDest(dir, now)
	name := filepath.Base(dest)

	if err := vacuumInto(ctx, dbPath, dest); err != nil {
		return Snapshot{}, err
	}

	info, err := os.Stat(dest)
	if err != nil {
		return Snapshot{}, fmt.Errorf("stat snapshot: %w", err)
	}
	snap := Snapshot{Path: dest, Name: name, Size: info.Size(), CreatedAt: now}

	if keep > 0 {
		if _, err := Prune(dir, keep); err != nil {
			return snap, err
		}
	}
	return snap, nil
}

func vacuumInto(ctx context.Context, dbPath, dest string) error {
	dsn := sqlitepath.URI(dbPath) + "?_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() { _ = db.Close() }()

	// safety: VACUUM INTO takes a string literal, not a bind parameter, so the
	// path must escape its own quotes to stay inside the literal.
	literal := "'" + strings.ReplaceAll(dest, "'", "''") + "'"
	if _, err := db.ExecContext(ctx, "VACUUM INTO "+literal); err != nil {
		return fmt.Errorf("vacuum into %s: %w", dest, err)
	}
	return nil
}

// List returns the snapshots in dir, newest first. A missing directory is not
// an error: it yields an empty list.
func List(dir string) ([]Snapshot, error) {
	matches, err := filepath.Glob(filepath.Join(dir, namePrefix+"*"+nameSuffix))
	if err != nil {
		return nil, err
	}
	snaps := make([]Snapshot, 0, len(matches))
	for _, p := range matches {
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		snaps = append(snaps, Snapshot{
			Path:      p,
			Name:      filepath.Base(p),
			Size:      info.Size(),
			CreatedAt: parseSnapshotTime(filepath.Base(p), info.ModTime()),
		})
	}
	sort.Slice(snaps, func(i, j int) bool {
		return snaps[i].CreatedAt.After(snaps[j].CreatedAt)
	})
	return snaps, nil
}

// parseSnapshotTime falls back to the file modification time when the name does
// not parse.
func parseSnapshotTime(name string, fallback time.Time) time.Time {
	stamp := strings.TrimSuffix(strings.TrimPrefix(name, namePrefix), nameSuffix)
	if t, err := time.Parse(timeLayout, stamp); err == nil {
		return t.UTC()
	}
	return fallback.UTC()
}

// NewestSnapshotAge returns the age of the newest snapshot in dir relative to
// now, and whether any snapshot exists.
func NewestSnapshotAge(dir string, now time.Time) (age time.Duration, exists bool, err error) {
	snaps, err := List(dir)
	if err != nil {
		return 0, false, err
	}
	if len(snaps) == 0 {
		return 0, false, nil
	}
	return now.Sub(snaps[0].CreatedAt), true, nil
}

// ShouldBackupNow reports whether a scheduled backup is due: when no snapshot
// exists yet, or the newest is at least interval old.
func ShouldBackupNow(age time.Duration, exists bool, interval time.Duration) bool {
	return !exists || age >= interval
}

// DueForBackup reports whether the serve daemon should take a snapshot now. It
// judges by snapshot age rather than process uptime, which survives the frequent
// daemon restarts that reset an uptime ticker before it reaches the interval.
func DueForBackup(dir string, now time.Time, interval time.Duration) (bool, error) {
	age, exists, err := NewestSnapshotAge(dir, now)
	if err != nil {
		return false, err
	}
	return ShouldBackupNow(age, exists, interval), nil
}

// Prune removes all but the keep newest snapshots in dir and returns the names
// removed, oldest first. keep <= 0 removes nothing.
func Prune(dir string, keep int) ([]string, error) {
	if keep <= 0 {
		return nil, nil
	}
	snaps, err := List(dir)
	if err != nil {
		return nil, err
	}
	if len(snaps) <= keep {
		return nil, nil
	}
	var removed []string
	for _, s := range snaps[keep:] {
		if err := os.Remove(s.Path); err != nil {
			return removed, fmt.Errorf("prune %s: %w", s.Name, err)
		}
		removed = append(removed, s.Name)
	}
	return removed, nil
}

// Restore overwrites the database at dbPath with the snapshot at snapshotPath,
// removing the WAL and SHM sidecars so a stale write-ahead log cannot shadow
// the restored file. The caller must ensure no server is running against dbPath.
func Restore(ctx context.Context, snapshotPath, dbPath string) error {
	if err := verifyDatabase(ctx, snapshotPath); err != nil {
		return fmt.Errorf("snapshot %s is not a valid database: %w", snapshotPath, err)
	}
	dbPath, err := resolvedPath(dbPath)
	if err != nil {
		return fmt.Errorf("resolve restore destination: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return fmt.Errorf("create database dir: %w", err)
	}
	if err := copyFile(snapshotPath, dbPath); err != nil {
		return err
	}
	for _, sidecar := range []string{dbPath + "-wal", dbPath + "-shm"} {
		if err := os.Remove(sidecar); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove %s: %w", sidecar, err)
		}
	}
	return nil
}

// verifyDatabase rejects an empty, corrupt or non-database file before it overwrites
// live data.
func verifyDatabase(ctx context.Context, path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return errors.New("empty snapshot file")
	}

	db, err := sql.Open("sqlite", sqlitepath.URI(path)+"?mode=ro")
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	var result string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return fmt.Errorf("integrity check failed: %s", result)
	}
	return nil
}

// copyFile writes src to dst atomically, via a temp file in the same directory.
// CopyFile streams src into dst through a temp file in dst's directory and
// renames it into place, so a reader never sees a half-written file.
func CopyFile(src, dst string) error { return copyFile(src, dst) }

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open snapshot: %w", err)
	}
	defer func() { _ = in.Close() }()

	tmp, err := os.CreateTemp(filepath.Dir(dst), filepath.Base(dst)+".restore-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("copy snapshot: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("replace database: %w", err)
	}
	return nil
}

// LatestAlias is the stable offsite name uploaded beside each timestamped
// snapshot, so a puller fetches one known key instead of listing the bucket.
const LatestAlias = "latest.db"

// Verify rejects a corrupt or non-database file. Exported for the pull path,
// which must judge a downloaded file before it can compare or install it.
func Verify(ctx context.Context, path string) error {
	return verifyDatabase(ctx, path)
}

// Activity is the newest ticket-level write in a database: the moment a
// ticket, event, or comment last changed. Two databases with the same
// activity hold the same ticket history; a later activity holds more of it.
type Activity struct {
	At    time.Time
	Found bool
}

// activityColumns are the write timestamps of every table a person or agent
// changes on purpose. Check runs, cost reports, and heartbeats are left out
// because they are regenerated, not authored, and would make every ledger
// look newer than every snapshot; workflow and delivery-profile versions are
// left out because opening a fresh ledger seeds them, which would make an
// empty machine look newer than the snapshot it is about to pull.
var activityColumns = [][2]string{
	{"tickets", "updated_at"},
	{"ticket_events", "created_at"},
	{"ticket_comments", "created_at"},
	{"ticket_links", "created_at"},
	{"groups", "updated_at"},
	{"findings", "last_seen"},
	{"finding_labels", "added_at"},
	{"chores", "last_run"},
	{"chore_runs", "started_at"},
	{"escalations", "created_at"},
	{"revisions", "created_at"},
}

// LatestActivity reads the newest authored write in the database at path. A
// missing file or a database lacking a table reports no activity for it
// rather than an error, so a fresh machine can pull.
func LatestActivity(ctx context.Context, path string) (Activity, error) {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return Activity{}, nil
	}
	db, err := sql.Open("sqlite", sqlitepath.URI(path)+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return Activity{}, fmt.Errorf("open database: %w", err)
	}
	defer func() { _ = db.Close() }()

	var latest Activity
	for _, col := range activityColumns {
		var present int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?", col[0]).Scan(&present); err != nil {
			return Activity{}, fmt.Errorf("read activity: %w", err)
		}
		if present == 0 {
			continue
		}
		var raw sql.NullString
		if err := db.QueryRowContext(ctx, "SELECT MAX("+col[1]+") FROM "+col[0]).Scan(&raw); err != nil {
			return Activity{}, fmt.Errorf("read activity from %s: %w", col[0], err)
		}
		if !raw.Valid {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, raw.String)
		if err != nil {
			return Activity{}, fmt.Errorf("parse activity %q: %w", raw.String, err)
		}
		if !latest.Found || at.After(latest.At) {
			latest = Activity{At: at, Found: true}
		}
	}
	return latest, nil
}

// PullDest returns the path a pulled snapshot lands at: a normal timestamped
// snapshot name, so `backup list` and `restore -f` treat it like any other.
func PullDest(dir string, now time.Time) string {
	return uniqueDest(dir, now)
}

// PartialSuffix marks a download still in flight; the name stays outside the
// snapshot glob so a broken download never counts as a fresh backup.
const PartialSuffix = ".partial"

// Hold records which machine may write the ledger. It lives in the ledger's
// own settings table so it travels inside every snapshot: a machine taking
// the ledger learns from the snapshot itself whether the previous holder
// let go.
type Hold struct {
	// State is HoldHeld or HoldReleased; empty means the ledger predates
	// holds and counts as released.
	State  string
	Holder string
	Since  time.Time
}

const (
	HoldHeld     = "held"
	HoldReleased = "released"

	// HoldStateKey and its siblings are the settings rows the marker uses.
	HoldStateKey  = "ledger_state"
	HoldHolderKey = "ledger_holder"
	HoldSinceKey  = "ledger_since"
)

// Released reports whether a machine may take the ledger without force.
func (h Hold) Released() bool { return h.State != HoldHeld }

// HeldBy reports whether host holds the ledger.
func (h Hold) HeldBy(host string) bool { return h.State == HoldHeld && h.Holder == host }

// ReadHold reads the hold marker from the database at path. A database
// without a settings table or without the keys reports the zero Hold.
func ReadHold(ctx context.Context, path string) (Hold, error) {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return Hold{}, nil
	}
	db, err := sql.Open("sqlite", sqlitepath.URI(path)+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return Hold{}, fmt.Errorf("open database: %w", err)
	}
	defer func() { _ = db.Close() }()
	var present int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'settings'").Scan(&present); err != nil {
		return Hold{}, fmt.Errorf("read hold: %w", err)
	}
	if present == 0 {
		return Hold{}, nil
	}
	rows, err := db.QueryContext(ctx, "SELECT key, value FROM settings WHERE key IN (?, ?, ?)", HoldStateKey, HoldHolderKey, HoldSinceKey)
	if err != nil {
		return Hold{}, fmt.Errorf("read hold: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var h Hold
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return Hold{}, fmt.Errorf("read hold: %w", err)
		}
		switch k {
		case HoldStateKey:
			h.State = v
		case HoldHolderKey:
			h.Holder = v
		case HoldSinceKey:
			if t, err := time.Parse(time.RFC3339, v); err == nil {
				h.Since = t
			}
		}
	}
	return h, rows.Err()
}

// WriteHold records the hold marker in the database at path, which must
// already be a migrated ledger.
func WriteHold(ctx context.Context, path string, h Hold) error {
	db, err := sql.Open("sqlite", sqlitepath.URI(path)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() { _ = db.Close() }()
	since := h.Since
	if since.IsZero() {
		since = time.Now()
	}
	for k, v := range map[string]string{
		HoldStateKey:  h.State,
		HoldHolderKey: h.Holder,
		HoldSinceKey:  since.UTC().Format(time.RFC3339),
	} {
		if _, err := db.ExecContext(ctx, "INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value", k, v); err != nil {
			return fmt.Errorf("write hold %s: %w", k, err)
		}
	}
	return nil
}

// HostName names this machine in hold markers: the short host name, so
// the same laptop reads as itself across networks.
func HostName() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "unknown"
	}
	if i := strings.IndexByte(h, '.'); i > 0 {
		h = h[:i]
	}
	return h
}
