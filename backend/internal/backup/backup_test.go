package backup

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func makeDB(t *testing.T, path string, values ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`CREATE TABLE marks (v TEXT)`); err != nil {
		t.Fatalf("create: %v", err)
	}
	for _, v := range values {
		if _, err := db.Exec(`INSERT INTO marks (v) VALUES (?)`, v); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}
}

func readMarks(t *testing.T, path string) []string {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.Query(`SELECT v FROM marks ORDER BY v`)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			t.Fatalf("scan: %v", err)
		}
		out = append(out, v)
	}
	return out
}

func TestRunSnapshotsLiveData(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "src.db")
	makeDB(t, dbPath, "alpha", "beta")
	backupDir := filepath.Join(dir, "backups")

	snap, err := Run(context.Background(), dbPath, backupDir, 0)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if snap.Size <= 0 {
		t.Errorf("snapshot size = %d, want > 0", snap.Size)
	}
	got := readMarks(t, snap.Path)
	if len(got) != 2 || got[0] != "alpha" || got[1] != "beta" {
		t.Errorf("snapshot marks = %v, want [alpha beta]", got)
	}
}

func TestRunMissingDatabase(t *testing.T) {
	dir := t.TempDir()
	if _, err := Run(context.Background(), filepath.Join(dir, "nope.db"), dir, 0); err == nil {
		t.Error("expected error for missing database")
	}
}

func TestRunPrunesToKeep(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "src.db")
	makeDB(t, dbPath, "x")
	backupDir := filepath.Join(dir, "backups")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		t.Fatal(err)
	}
	seedSnapshots(t, backupDir, 3)

	if _, err := Run(context.Background(), dbPath, backupDir, 2); err != nil {
		t.Fatalf("run: %v", err)
	}
	snaps, err := List(backupDir)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(snaps) != 2 {
		t.Errorf("after prune got %d snapshots, want 2", len(snaps))
	}
	if !snaps[0].CreatedAt.After(snaps[1].CreatedAt) {
		t.Errorf("snapshots not newest-first: %v", snaps)
	}
}

func TestListNewestFirst(t *testing.T) {
	dir := t.TempDir()
	seedSnapshots(t, dir, 3)
	snaps, err := List(dir)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(snaps) != 3 {
		t.Fatalf("got %d, want 3", len(snaps))
	}
	for i := 1; i < len(snaps); i++ {
		if snaps[i-1].CreatedAt.Before(snaps[i].CreatedAt) {
			t.Errorf("not newest-first at %d: %v then %v", i, snaps[i-1].CreatedAt, snaps[i].CreatedAt)
		}
	}
}

func TestListEmptyDir(t *testing.T) {
	snaps, err := List(filepath.Join(t.TempDir(), "missing"))
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(snaps) != 0 {
		t.Errorf("got %d, want 0", len(snaps))
	}
}

func TestPruneKeepsNewest(t *testing.T) {
	dir := t.TempDir()
	seedSnapshots(t, dir, 5)
	removed, err := Prune(dir, 2)
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if len(removed) != 3 {
		t.Errorf("removed %d, want 3", len(removed))
	}
	snaps, _ := List(dir)
	if len(snaps) != 2 {
		t.Errorf("remaining %d, want 2", len(snaps))
	}
}

func TestPruneZeroKeepsAll(t *testing.T) {
	dir := t.TempDir()
	seedSnapshots(t, dir, 3)
	removed, err := Prune(dir, 0)
	if err != nil || removed != nil {
		t.Errorf("prune(0) = %v, %v; want nil, nil", removed, err)
	}
	if snaps, _ := List(dir); len(snaps) != 3 {
		t.Errorf("remaining %d, want 3", len(snaps))
	}
}

func TestRestoreReplacesDatabase(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "src.db")
	makeDB(t, srcPath, "snapshotted")
	backupDir := filepath.Join(dir, "backups")
	snap, err := Run(context.Background(), srcPath, backupDir, 0)
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	target := filepath.Join(dir, "live.db")
	makeDB(t, target, "stale")
	// safety: stale sidecars restore must clear.
	if err := os.WriteFile(target+"-wal", []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target+"-shm", []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := Restore(context.Background(), snap.Path, target); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := readMarks(t, target); len(got) != 1 || got[0] != "snapshotted" {
		t.Errorf("restored marks = %v, want [snapshotted]", got)
	}
	if _, err := os.Stat(target + "-wal"); !os.IsNotExist(err) {
		t.Error("wal sidecar not removed")
	}
	if _, err := os.Stat(target + "-shm"); !os.IsNotExist(err) {
		t.Error("shm sidecar not removed")
	}
}

func TestRestoreRejectsNonDatabase(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.db")
	if err := os.WriteFile(bad, []byte("not a database"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "live.db")
	makeDB(t, target, "keepme")
	if err := Restore(context.Background(), bad, target); err == nil {
		t.Error("expected error restoring a non-database file")
	}
	if got := readMarks(t, target); len(got) != 1 || got[0] != "keepme" {
		t.Errorf("live db altered by failed restore: %v", got)
	}
}

func TestUniqueDestAvoidsCollision(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	first := uniqueDest(dir, now)
	if err := os.WriteFile(first, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	second := uniqueDest(dir, now)
	if second == first {
		t.Errorf("uniqueDest returned existing path %s", second)
	}
}

func TestDueForBackupNoSnapshots(t *testing.T) {
	dir := t.TempDir()
	due, err := DueForBackup(dir, time.Now(), 24*time.Hour)
	if err != nil {
		t.Fatalf("due: %v", err)
	}
	if !due {
		t.Error("with no snapshots a backup must be due")
	}
}

func TestDueForBackupNewestOlderThanInterval(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 7, 17, 12, 0, 0, 0, time.UTC)
	writeSnapshotAt(t, dir, now.Add(-25*time.Hour))
	due, err := DueForBackup(dir, now, 24*time.Hour)
	if err != nil {
		t.Fatalf("due: %v", err)
	}
	if !due {
		t.Error("newest snapshot older than interval must be due")
	}
}

func TestDueForBackupFreshNewest(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 7, 17, 12, 0, 0, 0, time.UTC)
	writeSnapshotAt(t, dir, now.Add(-48*time.Hour))
	writeSnapshotAt(t, dir, now.Add(-1*time.Hour))
	due, err := DueForBackup(dir, now, 24*time.Hour)
	if err != nil {
		t.Fatalf("due: %v", err)
	}
	if due {
		t.Error("a snapshot newer than the interval must not be due")
	}
}

func TestShouldBackupNowAcrossIntervalBoundary(t *testing.T) {
	const interval = 24 * time.Hour
	if ShouldBackupNow(interval-time.Nanosecond, true, interval) {
		t.Error("just under the interval must not be due")
	}
	if !ShouldBackupNow(interval, true, interval) {
		t.Error("exactly the interval must be due")
	}
	if !ShouldBackupNow(interval+time.Nanosecond, true, interval) {
		t.Error("past the interval must be due")
	}
	if !ShouldBackupNow(0, false, interval) {
		t.Error("no snapshot must be due regardless of age")
	}
}

func TestNewestSnapshotAgeEmptyDir(t *testing.T) {
	_, exists, err := NewestSnapshotAge(t.TempDir(), time.Now())
	if err != nil {
		t.Fatalf("age: %v", err)
	}
	if exists {
		t.Error("empty dir must report no snapshot")
	}
}

func writeSnapshotAt(t *testing.T, dir string, at time.Time) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, snapshotName(at)), []byte("snap"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func seedSnapshots(t *testing.T, dir string, n int) {
	t.Helper()
	base := time.Date(2026, 6, 11, 12, 0, 0, 0, time.UTC)
	for i := 0; i < n; i++ {
		name := snapshotName(base.Add(time.Duration(i) * time.Minute))
		if err := os.WriteFile(filepath.Join(dir, name), []byte("snap"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// makeLedger writes the three ticket tables LatestActivity reads, with one
// row each at the given instants (empty means an empty table).
func makeLedger(t *testing.T, path, ticket, event, comment string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = db.Close() }()
	stmts := []string{
		`CREATE TABLE tickets (id INTEGER PRIMARY KEY, updated_at TEXT)`,
		`CREATE TABLE ticket_events (id INTEGER PRIMARY KEY, created_at TEXT)`,
		`CREATE TABLE ticket_comments (id INTEGER PRIMARY KEY, created_at TEXT)`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("create: %v", err)
		}
	}
	rows := []struct{ table, col, v string }{
		{"tickets", "updated_at", ticket},
		{"ticket_events", "created_at", event},
		{"ticket_comments", "created_at", comment},
	}
	for _, r := range rows {
		if r.v == "" {
			continue
		}
		if _, err := db.Exec(`INSERT INTO `+r.table+` (`+r.col+`) VALUES (?)`, r.v); err != nil {
			t.Fatalf("insert %s: %v", r.table, err)
		}
	}
}

func TestLatestActivityPicksTheNewestAcrossTables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.db")
	makeLedger(t, path, "2026-09-01T00:00:00Z", "2026-09-03T12:00:00Z", "2026-09-02T00:00:00Z")

	got, err := LatestActivity(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || !got.At.Equal(time.Date(2026, 9, 3, 12, 0, 0, 0, time.UTC)) {
		t.Errorf("activity = %+v", got)
	}
}

func TestLatestActivityReportsNoneForMissingOrEmpty(t *testing.T) {
	dir := t.TempDir()
	if got, err := LatestActivity(context.Background(), filepath.Join(dir, "absent.db")); err != nil || got.Found {
		t.Errorf("missing file: %+v, %v", got, err)
	}
	empty := filepath.Join(dir, "empty.db")
	makeLedger(t, empty, "", "", "")
	if got, err := LatestActivity(context.Background(), empty); err != nil || got.Found {
		t.Errorf("empty tables: %+v, %v", got, err)
	}
	other := filepath.Join(dir, "other.db")
	makeDB(t, other, "x")
	if got, err := LatestActivity(context.Background(), other); err != nil || got.Found {
		t.Errorf("no ticket tables: %+v, %v", got, err)
	}
}

func TestHoldRoundTripAndLegacy(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "ledger.db")
	makeDB(t, path, "x")
	if h, err := ReadHold(ctx, path); err != nil || !h.Released() || h.State != "" {
		t.Errorf("no settings table: %+v, %v", h, err)
	}
	if h, err := ReadHold(ctx, filepath.Join(t.TempDir(), "absent.db")); err != nil || !h.Released() {
		t.Errorf("missing file: %+v, %v", h, err)
	}

	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if err := WriteHold(ctx, path, Hold{State: HoldHeld, Holder: "desktop"}); err != nil {
		t.Fatal(err)
	}
	h, err := ReadHold(ctx, path)
	if err != nil || !h.HeldBy("desktop") || h.Released() || h.Since.IsZero() {
		t.Errorf("held: %+v, %v", h, err)
	}
	if err := WriteHold(ctx, path, Hold{State: HoldReleased, Holder: "desktop"}); err != nil {
		t.Fatal(err)
	}
	if h, _ := ReadHold(ctx, path); !h.Released() || h.HeldBy("desktop") {
		t.Errorf("released: %+v", h)
	}
}

func snapshotName(t time.Time) string {
	return namePrefix + t.UTC().Format(timeLayout) + nameSuffix
}
