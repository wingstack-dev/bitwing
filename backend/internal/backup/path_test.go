package backup

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestBackupOperationsUseLiteralSQLitePaths(t *testing.T) {
	for name, suffix := range map[string]string{
		"hash":    "#fragment",
		"query":   "?mode=rw",
		"percent": "%23",
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			source := filepath.Join(root, "ledger"+suffix+".db")
			seedLiteralLedger(t, filepath.Join(root, "seed.db"), source)

			ctx := context.Background()
			wantAt := time.Date(2026, 9, 8, 0, 0, 0, 0, time.UTC)
			if err := WriteHold(ctx, source, Hold{State: HoldHeld, Holder: "backup-test", Since: wantAt}); err != nil {
				t.Fatalf("write hold: %v", err)
			}
			if got, err := ReadHold(ctx, source); err != nil || !got.HeldBy("backup-test") {
				t.Fatalf("read hold = %+v, err=%v", got, err)
			}
			if got, err := LatestActivity(ctx, source); err != nil || !got.Found || !got.At.Equal(wantAt) {
				t.Fatalf("source activity = %+v, err=%v", got, err)
			}

			backupDir := filepath.Join(root, "backups"+suffix)
			snap, err := Run(ctx, source, backupDir, 0)
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			if snap.Size <= 0 {
				t.Fatalf("snapshot size = %d, want > 0", snap.Size)
			}
			if got, err := LatestActivity(ctx, snap.Path); err != nil || !got.Found || !got.At.Equal(wantAt) {
				t.Fatalf("snapshot activity = %+v, err=%v", got, err)
			}
			if err := Verify(ctx, snap.Path); err != nil {
				t.Fatalf("verify snapshot: %v", err)
			}

			directDest := filepath.Join(root, "snapshot"+suffix+".db")
			if err := vacuumInto(ctx, source, directDest); err != nil {
				t.Fatalf("vacuum into literal destination: %v", err)
			}
			if err := Verify(ctx, directDest); err != nil {
				t.Fatalf("verify literal destination: %v", err)
			}

			target := filepath.Join(root, "restored"+suffix+".db")
			if err := Restore(ctx, snap.Path, target); err != nil {
				t.Fatalf("restore: %v", err)
			}
			if got, err := LatestActivity(ctx, target); err != nil || !got.Found || !got.At.Equal(wantAt) {
				t.Fatalf("restored activity = %+v, err=%v", got, err)
			}
			if got, err := ReadHold(ctx, target); err != nil || !got.HeldBy("backup-test") {
				t.Fatalf("restored hold = %+v, err=%v", got, err)
			}
		})
	}
}

func TestRestoreRejectsCorruptHashPathWithoutChangingTarget(t *testing.T) {
	root := t.TempDir()
	truncated := filepath.Join(root, "snapshot")
	corrupt := truncated + "#fragment.db"
	makeDB(t, truncated, "decoy")
	if err := os.WriteFile(corrupt, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(root, "target.db")
	makeDB(t, target, "keep")
	want, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if err := Restore(context.Background(), corrupt, target); err == nil {
		t.Fatal("restore accepted a corrupt hash-path snapshot")
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("failed restore changed the destination")
	}
}

func seedLiteralLedger(t *testing.T, seed, target string) {
	t.Helper()
	db, err := sql.Open("sqlite", seed)
	if err != nil {
		t.Fatalf("open seed: %v", err)
	}
	if _, err := db.Exec(`CREATE TABLE tickets (id INTEGER PRIMARY KEY, updated_at TEXT)`); err != nil {
		_ = db.Close()
		t.Fatalf("create tickets: %v", err)
	}
	if _, err := db.Exec(`CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
		_ = db.Close()
		t.Fatalf("create settings: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO tickets (updated_at) VALUES ('2026-09-08T00:00:00Z')`); err != nil {
		_ = db.Close()
		t.Fatalf("insert ticket: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(seed, target); err != nil {
		t.Fatalf("rename seed: %v", err)
	}
}
