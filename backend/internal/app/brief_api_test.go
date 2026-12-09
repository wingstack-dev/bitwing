package app

import (
	"net/http"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestBriefAPI(t *testing.T) {
	ts := newActivityServer(t)

	var b work.Brief
	if code := getJSON(t, ts.URL+"/api/work/brief", &b); code != http.StatusOK {
		t.Fatalf("brief status = %d", code)
	}
	found := false
	for _, seg := range b.Segments {
		for _, e := range seg.Entries {
			if e.Kind == work.ActivityConfig {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("brief missing seeded config activity: %+v", b.Segments)
	}

	if code := getJSON(t, ts.URL+"/api/work/brief?actor=ghost", &b); code != http.StatusOK {
		t.Fatalf("filtered status = %d", code)
	}
	for _, seg := range b.Segments {
		if len(seg.Entries) != 0 {
			t.Errorf("actor=ghost leaked entries: %+v", seg.Entries)
		}
	}
}
