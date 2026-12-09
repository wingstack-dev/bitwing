package work

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenRefusesDefaultDatabaseWithoutBITWINGDB(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("BITWING_DB", "")

	_, err := Open(t.Context(), DBPath())
	if err == nil {
		t.Fatal("Open(DBPath()) succeeded with BITWING_DB unset, want refusal")
	}
	if !strings.Contains(err.Error(), "BITWING_DB") {
		t.Errorf("error = %v, want it to name BITWING_DB", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".bitwing")); !os.IsNotExist(err) {
		t.Errorf("refused open created %s (stat err = %v)", filepath.Join(home, ".bitwing"), err)
	}
}

func TestOpenAllowsIsolatedDatabases(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BITWING_DB", "")

	named, err := Open(t.Context(), filepath.Join(t.TempDir(), "named.db"))
	if err != nil {
		t.Fatalf("open named database: %v", err)
	}
	if err := named.Close(); err != nil {
		t.Fatalf("close named database: %v", err)
	}

	// safety: BITWING_DB is the sanctioned escape hatch the suite's helpers rely on.
	t.Setenv("BITWING_DB", filepath.Join(t.TempDir(), "env.db"))
	env, err := Open(t.Context(), DBPath())
	if err != nil {
		t.Fatalf("open BITWING_DB database: %v", err)
	}
	if err := env.Close(); err != nil {
		t.Fatalf("close BITWING_DB database: %v", err)
	}
}
