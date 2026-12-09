package backup

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEmptySnapshotIsRejectedWithoutChangingDestination(t *testing.T) {
	for label, name := range map[string]string{"plain": "empty.db", "special": "empty #?%23.db"} {
		t.Run(label, func(t *testing.T) {
			root := t.TempDir()
			snapshot := filepath.Join(root, name)
			if err := os.WriteFile(snapshot, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := Verify(t.Context(), snapshot); err == nil || !strings.Contains(err.Error(), "empty") {
				t.Errorf("Verify = %v, want empty snapshot error", err)
			}
			target := filepath.Join(root, "target.db")
			makeDB(t, target, "keep")
			before := map[string][]byte{}
			for _, suffix := range []string{"", "-wal", "-shm"} {
				path := target + suffix
				if suffix != "" {
					if err := os.WriteFile(path, []byte("preserve sidecar"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				before[path] = data
			}
			if err := Restore(t.Context(), snapshot, target); err == nil || !strings.Contains(err.Error(), "empty") {
				t.Errorf("Restore = %v, want empty snapshot error", err)
			}
			for path, want := range before {
				got, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(got, want) {
					t.Errorf("refused restore changed %s: %v", path, err)
				}
			}
			missing := filepath.Join(root, "absent", "target.db")
			if err := Restore(t.Context(), snapshot, missing); err == nil {
				t.Error("empty restore to missing destination succeeded")
			}
			if _, err := os.Stat(filepath.Dir(missing)); !os.IsNotExist(err) {
				t.Errorf("refused restore created destination directory: %v", err)
			}
		})
	}
}

func TestSnapshotWithoutBitwingTablesRemainsValid(t *testing.T) {
	root := t.TempDir()
	snapshot := filepath.Join(root, "schema-free.db")
	db, err := sql.Open("sqlite", snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA user_version = 1"); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(snapshot)
	if err != nil || info.Size() == 0 {
		t.Fatalf("nonempty fixture: %v %v", info, err)
	}
	if err := Verify(t.Context(), snapshot); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "target.db")
	makeDB(t, target, "replace")
	if err := Restore(t.Context(), snapshot, target); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("valid snapshot was not restored: %v", err)
	}
}
