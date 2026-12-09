package main

import (
	"context"
	"database/sql"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestReadCommandMigratesLedgerBeforeQuerying(t *testing.T) {
	useTempWorkDB(t)
	s, err := openLocalStore(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+work.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE frictions (
		id INTEGER PRIMARY KEY, message TEXT NOT NULL, kind TEXT NOT NULL DEFAULT '',
		source TEXT NOT NULL DEFAULT '', actor TEXT NOT NULL DEFAULT '',
		ticket TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO frictions
		(id, message, kind, source, actor, ticket, created_at)
		VALUES (1, 'unclear setup', 'usability', 'manual', 'lead', '', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	q, err := openLocalStore(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	findings, err := q.ListFindings(context.Background(), work.FindingFilter{All: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 1 || findings[0].Kind != work.FindingKindFriction || findings[0].Title != "unclear setup" {
		t.Fatalf("migrated findings = %+v", findings)
	}
}
