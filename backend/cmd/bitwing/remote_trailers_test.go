package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/bitwingconfig"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

type fakeTrailerLedger struct {
	tickets map[string][2]string
	groups  map[int64]string
}

func (f fakeTrailerLedger) ticketGroup(_ context.Context, raw string) (string, string, error) {
	kg, ok := f.tickets[strings.ToUpper(raw)]
	if !ok {
		return "", "", errors.New("ticket missing")
	}
	return kg[0], kg[1], nil
}

func (f fakeTrailerLedger) groupKey(_ context.Context, id int64) (string, error) {
	g, ok := f.groups[id]
	if !ok {
		return "", errors.New("group missing")
	}
	return g, nil
}

func TestCommitTrailersFromAnyLedger(t *testing.T) {
	ledger := fakeTrailerLedger{
		tickets: map[string][2]string{"BW-1": {"BW-1", ""}, "BW-2": {"BW-2", "G-7"}, "BW-3": {"BW-3", "G-7"}, "3": {"BW-3", "G-7"}},
		groups:  map[int64]string{9: "G-9"},
	}
	ctx := context.Background()

	lines, err := commitTrailersFrom(ctx, ledger, []string{"BW-1", "BW-2", "bw-2", "BW-3", "3"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(lines, "\n"); got != "Tickets: BW-1, BW-2, BW-3\nGroup: G-7" {
		t.Errorf("trailers = %q", got)
	}

	lines, err = commitTrailersFrom(ctx, ledger, nil, 9)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(lines, "\n"); got != "Group: G-9" {
		t.Errorf("branch group trailers = %q", got)
	}

	if _, err := commitTrailersFrom(ctx, ledger, []string{"BW-4"}, 0); err == nil {
		t.Error("a ticket the ledger lacks must be refused")
	}
	if _, err := commitTrailersFrom(ctx, ledger, nil, 8); err == nil {
		t.Error("a group the ledger lacks must be refused")
	}
}

func TestTrailerLedgerFollowsTheConfiguredRemote(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BITWING_REMOTE", "")
	t.Setenv("BITWING_DB", filepath.Join(t.TempDir(), "work.db"))
	ctx := context.Background()

	l, closeLedger, err := trailerLedgerFor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	closeLedger()
	if _, ok := l.(ledgerTrailers).l.(*ledger.Local); !ok {
		t.Fatalf("no remote configured: ledger = %T, want local", l)
	}

	// safety: an explicit BITWING_DB bypasses the remote, so the remote case
	// runs without one.
	t.Setenv("BITWING_DB", "")
	host, err := work.Open(ctx, filepath.Join(t.TempDir(), "host.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Close() })
	created, err := host.CreateTicket(ctx, work.Ticket{Title: "On the host", Body: "## Summary\nRemote.\n"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(ledger.Handler(ledger.NewLocal(host), ledger.ServerOptions{}))
	t.Cleanup(srv.Close)
	cfg, err := bitwingconfig.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.UpsertHTTPProfile("desktop", srv.URL, "")
	if err := cfg.SetCurrent("desktop"); err != nil {
		t.Fatal(err)
	}
	if err := bitwingconfig.Save(cfg); err != nil {
		t.Fatal(err)
	}

	l, closeLedger, err = trailerLedgerFor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer closeLedger()
	if _, ok := l.(ledgerTrailers).l.(*ledger.Client); !ok {
		t.Fatalf("remote configured: ledger = %T, want the http client", l)
	}
	key, group, err := l.ticketGroup(ctx, created.Key)
	if err != nil || key != created.Key || group != "" {
		t.Fatalf("ticketGroup = %q, %q, %v", key, group, err)
	}
}
