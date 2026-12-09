package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/backup"
	"github.com/wingstack-dev/bitwing/backend/internal/bitwingconfig"
)

func TestScheduledCustomDatabaseLeavesPrimaryBackupsUntouched(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("BITWING_DB", "")
	dbPath := filepath.Join(home, "named", "named.db")
	writeLedger(t, dbPath, "2026-09-08T10:00:00Z")

	maybeScheduledBackup(dbPath)

	if _, err := os.Stat(filepath.Join(home, ".bitwing", "backups")); !os.IsNotExist(err) {
		t.Fatalf("custom database touched primary backup directory: %v", err)
	}
	snaps, err := backup.List(dbPath + ".backups")
	if err != nil || len(snaps) != 1 {
		t.Fatalf("custom snapshots = %v, error = %v", snaps, err)
	}
	if got := ledgerActivity(t, snaps[0].Path); got != "2026-09-08T10:00:00Z" {
		t.Fatalf("snapshot activity = %q", got)
	}
}

func TestBackupCommandsKeepCustomLineagesSeparate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	primary := filepath.Join(home, ".bitwing", "bitwing.db")
	first := filepath.Join(home, "named", "first.db")
	second := filepath.Join(home, "named", "second.db")
	for _, path := range []string{primary, first, second} {
		writeLedger(t, path, "2026-09-08T10:00:00Z")
	}
	t.Setenv("BITWING_DB", first)
	marker := filepath.Join(home, "upload-called")
	if err := bitwingconfig.Save(bitwingconfig.Config{Backup: bitwingconfig.BackupConfig{
		KeepCount: 1, UploadCommand: "touch " + marker,
	}}); err != nil {
		t.Fatal(err)
	}

	mustRunCLI(t, backupCmd(), "run", "--db", primary, "--no-upload", "-o", "json")
	for _, args := range [][]string{
		{"run", "--due", "-o", "json"},
		{"run", "--db", second, "-o", "json"},
		{"run", "-o", "json"},
	} {
		var result backupRan
		out := mustRunCLI(t, backupCmd(), args...)
		if err := json.Unmarshal([]byte(out), &result); err != nil {
			t.Fatal(err)
		}
		if result.Path == "" || result.Uploaded || result.UploadSkipped == "" {
			t.Fatalf("custom backup result = %s", out)
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("custom backup invoked primary upload: %v", err)
	}
	for _, path := range []string{primary, first, second} {
		out := mustRunCLI(t, backupCmd(), "list", "--db", path, "-o", "json")
		snaps := decodeNDJSON[backup.Snapshot](t, out)
		if len(snaps) != 1 {
			t.Fatalf("%s snapshots = %s", path, out)
		}
	}
	primaryOut := mustRunCLI(t, backupCmd(), "run", "--db", primary, "-o", "json")
	var result backupRan
	if err := json.Unmarshal([]byte(primaryOut), &result); err != nil || !result.Uploaded {
		t.Fatalf("primary upload = %s, %v", primaryOut, err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("primary upload was not invoked: %v", err)
	}
}

func TestScheduledCustomBackupSkipsConfiguredUpload(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dbPath := filepath.Join(home, "named.db")
	t.Setenv("BITWING_DB", dbPath)
	writeLedger(t, dbPath, "2026-09-08T10:00:00Z")
	marker := filepath.Join(home, "upload-called")
	if err := bitwingconfig.Save(bitwingconfig.Config{Backup: bitwingconfig.BackupConfig{UploadCommand: "touch " + marker}}); err != nil {
		t.Fatal(err)
	}
	maybeScheduledBackup(dbPath)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("scheduled custom backup invoked upload: %v", err)
	}
	snaps, err := backup.List(dbPath + ".backups")
	if err != nil || len(snaps) != 1 {
		t.Fatalf("scheduled snapshots = %v, %v", snaps, err)
	}
}

func TestCustomPullStagesAndRescuesBesideDestination(t *testing.T) {
	primary := pullFixture(t, "2026-09-08T10:00:00Z", "2026-09-08T08:00:00Z")
	custom := filepath.Join(os.Getenv("HOME"), "named", "restored.db")
	writeLedger(t, custom, "2026-09-09T10:00:00Z")
	out := mustRunCLI(t, backupCmd(), "pull", "--db", custom, "--force", "-o", "json")
	var result backupPulled
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	canonicalCustom, err := filepath.EvalSymlinks(custom)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(result.Snapshot) != canonicalCustom+".backups" || filepath.Dir(result.Rescue) != canonicalCustom+".backups" {
		t.Fatalf("pull did not isolate staging and rescue: %s", out)
	}
	if got := ledgerActivity(t, primary); got != "2026-09-08T08:00:00Z" {
		t.Fatalf("primary changed to %q", got)
	}
	if got := ledgerActivity(t, custom); got != "2026-09-08T10:00:00Z" {
		t.Fatalf("custom import activity = %q", got)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), ".bitwing", "backups")); !os.IsNotExist(err) {
		t.Fatalf("custom pull touched primary backups: %v", err)
	}
}
