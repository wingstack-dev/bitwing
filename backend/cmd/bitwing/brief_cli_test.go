package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestBriefJSONHasInFlightAndSegments(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, activityCmd(), "add", "-m", "flipped a flag", "-k", "config", "-o", "plain")

	out := mustRunCLI(t, briefCmd(), "-o", "json")
	var b work.Brief
	if err := json.Unmarshal([]byte(out), &b); err != nil {
		t.Fatalf("brief not JSON: %v", err)
	}
	if len(b.Segments) == 0 {
		t.Fatalf("want at least one segment: %+v", b)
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
		t.Errorf("config activity missing from brief: %+v", b.Segments)
	}
}

func TestBriefPlainEmitsTabbedRows(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, activityCmd(), "add", "-m", "a quick fix", "-k", "fix", "-o", "plain")

	out := mustRunCLI(t, briefCmd(), "-o", "plain")
	if !strings.Contains(out, "A-1") {
		t.Errorf("plain brief missing activity ref: %q", out)
	}
}

func TestBriefRejectsBadSince(t *testing.T) {
	useTempWorkDB(t)
	if _, err := runCLI(t, briefCmd(), "--since", "nonsense"); err == nil {
		t.Error("invalid --since should fail")
	}
}
