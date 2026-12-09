package work

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDatabasePathsAreLiteral(t *testing.T) {
	for name, suffix := range map[string]string{
		"plain": "plain", "hash": "#fragment", "query": "?mode=ro",
		"percent": "%23", "encoded_separator": "%2F", "space": " with spaces",
		"unicode": "日本語", "combined": " #?%25 &日本語",
	} {
		t.Run(name, func(t *testing.T) {
			for _, relative := range []bool{false, true} {
				label := "absolute"
				if relative {
					label = "relative"
				}
				t.Run(label, func(t *testing.T) {
					root := t.TempDir()
					t.Chdir(root)
					path := filepath.Join("directory"+suffix, "ledger"+suffix+".db")
					if !relative {
						path = filepath.Join(root, path)
					}
					want, err := filepath.Abs(path)
					if err != nil {
						t.Fatal(err)
					}
					s, err := Open(t.Context(), path)
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = s.Close() }()
					ticket, err := s.CreateTicket(t.Context(), Ticket{Title: "exact path"})
					if err != nil {
						t.Fatal(err)
					}
					assertDatabaseFile(t, s, want)
					if _, err := os.Stat(want); err != nil {
						t.Fatalf("configured file missing: %v", err)
					}
					if err := s.Close(); err != nil {
						t.Fatal(err)
					}
					reopened, err := Open(t.Context(), path)
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = reopened.Close() }()
					got, err := reopened.GetTicket(t.Context(), ticket.ID)
					if err != nil || got.Title != "exact path" {
						t.Fatalf("reopened ticket=%+v err=%v", got, err)
					}
				})
			}
		})
	}
}

func TestReadOnlyDatabasePathsAreLiteral(t *testing.T) {
	for name, suffix := range map[string]string{
		"hash": "#fragment", "query": "?mode=rw", "percent": "%23", "space": " with spaces",
		"combined": " #?%2F &日本語",
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			seed := filepath.Join(root, "seed.db")
			s, err := Open(t.Context(), seed)
			if err != nil {
				t.Fatal(err)
			}
			ticket, err := s.CreateTicket(t.Context(), Ticket{Title: "read-only fixture"})
			if err != nil {
				_ = s.Close()
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join("directory"+suffix, "ledger"+suffix+".db")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(seed, path); err != nil {
				t.Fatal(err)
			}
			absolute, err := filepath.Abs(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, selected := range []string{path, absolute} {
				reader, err := OpenReadOnly(t.Context(), selected)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = reader.Close() })
				assertDatabaseFile(t, reader, absolute)
				got, err := reader.GetTicket(t.Context(), ticket.ID)
				if err != nil || got.Title != "read-only fixture" {
					t.Fatalf("read ticket=%+v err=%v", got, err)
				}
				if _, err := reader.db.ExecContext(t.Context(), `UPDATE tickets SET title = 'changed'`); err == nil {
					t.Fatal("read-only open allowed a write")
				}
				var foreignKeys, queryOnly, busyTimeout int
				if err := reader.db.QueryRowContext(t.Context(), "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
					t.Fatal(err)
				}
				if err := reader.db.QueryRowContext(t.Context(), "PRAGMA query_only").Scan(&queryOnly); err != nil {
					t.Fatal(err)
				}
				if err := reader.db.QueryRowContext(t.Context(), "PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
					t.Fatal(err)
				}
				if foreignKeys != 1 || queryOnly != 1 || busyTimeout != 10000 {
					t.Fatalf("pragmas foreign_keys=%d query_only=%d busy_timeout=%d", foreignKeys, queryOnly, busyTimeout)
				}
				if err := reader.Close(); err != nil {
					t.Fatal(err)
				}
			}
			missing := path + ".missing"
			if reader, err := OpenReadOnly(t.Context(), missing); err == nil {
				_ = reader.Close()
				t.Fatal("read-only open created a missing database")
			}
			if _, err := os.Stat(missing); !os.IsNotExist(err) {
				t.Fatalf("missing database was created: %v", err)
			}
		})
	}
}

func assertDatabaseFile(t *testing.T, s *Store, want string) {
	t.Helper()
	var seq int
	var name, actual string
	if err := s.db.QueryRowContext(t.Context(), "PRAGMA database_list").Scan(&seq, &name, &actual); err != nil {
		t.Fatal(err)
	}
	actualInfo, err := os.Stat(actual)
	if err != nil {
		t.Fatal(err)
	}
	wantInfo, err := os.Stat(want)
	if err != nil {
		t.Fatalf("wanted database %q, opened %q: %v", want, actual, err)
	}
	if !os.SameFile(actualInfo, wantInfo) {
		t.Fatalf("wanted database %q, opened %q", want, actual)
	}
}

func TestDatabasePathWithLeadingSlashes(t *testing.T) {
	if filepath.Separator != '/' {
		t.Skip("POSIX double-slash path")
	}
	path := "/" + filepath.Join(t.TempDir(), "ledger #?%.db")
	s, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	assertDatabaseFile(t, s, path)
}
