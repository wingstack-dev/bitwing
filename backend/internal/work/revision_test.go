package work

import (
	"context"
	"path/filepath"
	"testing"
)

func TestRevisionMovesOnAnotherConnectionsWrite(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "revision.db")
	reader, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()

	before, err := reader.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}

	writer, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.CreateTicket(ctx, Ticket{Title: "written elsewhere"}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	after, err := reader.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after == before {
		t.Fatalf("revision stayed at %d after another connection wrote", before)
	}

	if _, err := reader.CreateTicket(ctx, Ticket{Title: "written here"}); err != nil {
		t.Fatal(err)
	}
	own, err := reader.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if own != after {
		t.Fatalf("revision moved to %d on this connection's own write; a writer must track those itself", own)
	}
}
