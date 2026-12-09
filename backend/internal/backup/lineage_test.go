package backup

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDatabaseBackupDirectories(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	canonicalHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	primary := filepath.Join(home, ".bitwing", "bitwing.db")
	for _, tc := range []struct{ path, want string }{
		{primary, filepath.Join(home, ".bitwing", "backups")},
		{filepath.Join(home, "named", "one.db"), filepath.Join(canonicalHome, "named", "one.db.backups")},
		{filepath.Join(home, "named", "two.db"), filepath.Join(canonicalHome, "named", "two.db.backups")},
	} {
		got, err := DirForDatabase(tc.path)
		if err != nil || got != tc.want {
			t.Fatalf("DirForDatabase(%q) = %q, %v; want %q", tc.path, got, err, tc.want)
		}
		if _, err := os.Stat(got); !os.IsNotExist(err) {
			t.Fatalf("resolving directory created it: %v", err)
		}
	}
}

func TestRestorePreservesDestinationAlias(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "snapshot.db")
	target := filepath.Join(dir, "target.db")
	alias := filepath.Join(dir, "alias.db")
	makeDB(t, source, "saved")
	makeDB(t, target, "old")
	if err := os.Symlink(target, alias); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target+"-wal", []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Restore(context.Background(), source, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Readlink(alias); err != nil {
		t.Fatalf("restore replaced destination alias: %v", err)
	}
	if _, err := os.Stat(target + "-wal"); !os.IsNotExist(err) {
		t.Fatalf("target WAL remains: %v", err)
	}
	if got := readMarks(t, target); len(got) != 1 || got[0] != "saved" {
		t.Fatalf("restored target marks = %v", got)
	}
}

func TestRestoreRejectsDanglingAlias(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "snapshot.db")
	missing := filepath.Join(dir, "missing.db")
	alias := filepath.Join(dir, "alias.db")
	makeDB(t, source, "saved")
	if err := os.Symlink(missing, alias); err != nil {
		t.Fatal(err)
	}
	if err := Restore(context.Background(), source, alias); err == nil {
		t.Fatal("restore accepted dangling alias")
	}
	if got, err := os.Readlink(alias); err != nil || got != missing {
		t.Fatalf("dangling alias changed: %q, %v", got, err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("missing target changed: %v", err)
	}
}

func TestDatabaseAliasesShareBackupDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	canonicalHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".bitwing"), 0o755); err != nil {
		t.Fatal(err)
	}
	primary := filepath.Join(home, ".bitwing", "bitwing.db")
	makeDB(t, primary)
	alias := filepath.Join(home, "alias.db")
	if err := os.Symlink(primary, alias); err != nil {
		t.Fatal(err)
	}
	got, err := DirForDatabase(alias)
	if err != nil || got != filepath.Join(home, ".bitwing", "backups") {
		t.Fatalf("primary alias = %q, %v", got, err)
	}
	if primary, err := IsPrimaryDatabase(alias); err != nil || !primary {
		t.Fatalf("primary alias classification = %v, %v", primary, err)
	}
	parentAlias := filepath.Join(home, "parent")
	if err := os.Symlink(filepath.Join(home, ".bitwing"), parentAlias); err != nil {
		t.Fatal(err)
	}
	got, err = DirForDatabase(filepath.Join(parentAlias, "new.db"))
	if err != nil || got != filepath.Join(canonicalHome, ".bitwing", "new.db.backups") {
		t.Fatalf("missing file through parent alias = %q, %v", got, err)
	}
}

func TestPrimaryDatabaseSymlinkKeepsPrimaryBackupDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".bitwing"), 0o755); err != nil {
		t.Fatal(err)
	}
	actual := filepath.Join(home, "actual.db")
	makeDB(t, actual)
	if err := os.Symlink(actual, filepath.Join(home, ".bitwing", "bitwing.db")); err != nil {
		t.Fatal(err)
	}
	got, err := DirForDatabase(actual)
	if err != nil || got != filepath.Join(home, ".bitwing", "backups") {
		t.Fatalf("relocated primary = %q, %v", got, err)
	}
}
