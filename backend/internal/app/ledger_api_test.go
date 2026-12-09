package app

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/backup"
)

func TestLedgerEndpointReportsTheHold(t *testing.T) {
	ts := newTestServer(t)
	get := func() ledgerReport {
		t.Helper()
		resp, err := http.Get(ts.URL + "/api/ledger")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var rep ledgerReport
		if err := json.NewDecoder(resp.Body).Decode(&rep); err != nil {
			t.Fatal(err)
		}
		return rep
	}
	rep := get()
	if rep.Host == "" || rep.State != "unmarked" || !rep.Released || rep.HeldHere {
		t.Errorf("unmarked ledger = %+v", rep)
	}
	if err := backup.WriteHold(context.Background(), os.Getenv("BITWING_DB"), backup.Hold{State: backup.HoldHeld, Holder: backup.HostName()}); err != nil {
		t.Fatal(err)
	}
	rep = get()
	if rep.State != backup.HoldHeld || !rep.HeldHere || rep.Released || rep.Since == "" {
		t.Errorf("held ledger = %+v", rep)
	}
}
