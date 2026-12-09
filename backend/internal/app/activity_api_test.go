package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/config"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// Seeds one logged config activity through the store.
func newActivityServer(t *testing.T) *httptest.Server {
	t.Helper()
	db := filepath.Join(t.TempDir(), "test.db")
	t.Setenv("BITWING_DB", db)

	ctx := context.Background()
	seed, err := work.Open(ctx, work.DBPath())
	if err != nil {
		t.Fatalf("open seed store: %v", err)
	}
	if _, err := seed.RecordActivity(ctx, work.Activity{
		Message: "flipped agent-alder to sonnet for mechanical work",
		Kind:    work.ActivityConfig,
		Actor:   "agent-birch",
	}); err != nil {
		t.Fatalf("seed activity: %v", err)
	}
	if err := seed.Close(); err != nil {
		t.Fatalf("close seed store: %v", err)
	}

	srv, err := NewServer(ctx, config.Config{HTTPAddr: ":0", DatabasePath: db})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewServer(srv.buildRouter())
	t.Cleanup(ts.Close)
	return ts
}

func TestActivityLogAPI(t *testing.T) {
	ts := newActivityServer(t)

	var entries []work.ActivityEntry
	if code := getJSON(t, ts.URL+"/api/work/activity", &entries); code != http.StatusOK {
		t.Fatalf("activity log status = %d", code)
	}
	if len(entries) != 1 || entries[0].Source != work.ActivitySourceAction || entries[0].Kind != work.ActivityConfig {
		t.Fatalf("entries = %+v", entries)
	}

	if code := getJSON(t, ts.URL+"/api/work/activity?actor=ghost", &entries); code != http.StatusOK {
		t.Fatalf("filtered status = %d", code)
	}
	if len(entries) != 0 {
		t.Errorf("actor=ghost returned %d, want 0", len(entries))
	}
}

func TestActivityRecordAPI(t *testing.T) {
	ts := newActivityServer(t)

	var a work.Activity
	if code := postJSON(t, ts.URL+"/api/work/activity",
		map[string]any{"message": "patched the symlink", "kind": "fix"}, &a); code != http.StatusOK {
		t.Fatalf("record status = %d", code)
	}
	if a.Key != "A-2" || a.Kind != work.ActivityFix {
		t.Errorf("recorded activity = %+v", a)
	}

	var errBody map[string]string
	if code := postJSON(t, ts.URL+"/api/work/activity", map[string]any{"message": "  "}, &errBody); code != http.StatusBadRequest {
		t.Errorf("record without message status = %d, want 400", code)
	}
}

func TestRecordActivityNamingAMissingTicketIsNotFound(t *testing.T) {
	ts := newActivityServer(t)

	var body map[string]string
	if code := postJSON(t, ts.URL+"/api/work/activity",
		map[string]string{"message": "a note", "ticket": "BW-424242"}, &body); code != http.StatusNotFound {
		t.Errorf("recording against a missing ticket = %d, want 404", code)
	}
}
