package app

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/config"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestNewServerServesConfiguredDatabaseOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("BITWING_DB", "")
	named := filepath.Join(t.TempDir(), "named.db")

	srv, err := NewServer(t.Context(), config.Config{HTTPAddr: ":0", DatabasePath: named})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = srv.work.Close() })
	ts := httptest.NewServer(srv.buildRouter())
	t.Cleanup(ts.Close)

	var created work.Ticket
	if code := postJSON(t, ts.URL+"/api/work/tickets",
		map[string]any{"title": "named database only", "priority": "P2"}, &created); code != http.StatusCreated {
		t.Fatalf("create ticket status = %d", code)
	}

	defaultDB := filepath.Join(home, ".bitwing", "bitwing.db")
	if _, err := os.Stat(defaultDB); !os.IsNotExist(err) {
		t.Fatalf("server touched the default database %s (stat err = %v)", defaultDB, err)
	}

	store, err := work.Open(t.Context(), named)
	if err != nil {
		t.Fatalf("open named database: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	tickets, err := store.ListTickets(t.Context(), work.TicketFilter{})
	if err != nil {
		t.Fatalf("list tickets: %v", err)
	}
	if len(tickets) != 1 || tickets[0].Key != created.Key {
		t.Fatalf("named database holds %+v, want only %s", tickets, created.Key)
	}
}

func TestNewServerFallsBackToDefaultDatabase(t *testing.T) {
	db := filepath.Join(t.TempDir(), "fallback.db")
	t.Setenv("BITWING_DB", db)

	srv, err := NewServer(t.Context(), config.Config{HTTPAddr: ":0"})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = srv.work.Close() })

	if _, err := os.Stat(db); err != nil {
		t.Fatalf("empty DatabasePath did not open %s: %v", db, err)
	}
}
