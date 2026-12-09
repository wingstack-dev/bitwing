package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestActivityAddListShow(t *testing.T) {
	useTempWorkDB(t)

	mustRunCLI(t, activityCmd(), "add", "-m", "flipped agent-alder to sonnet", "-k", "config", "-o", "plain")
	mustRunCLI(t, activityCmd(), "add", "-m", "patched the symlink", "-k", "fix", "-o", "plain")

	out := mustRunCLI(t, activityCmd(), "list", "-o", "json")
	entries := decodeNDJSON[struct{ Ref, Kind, Actor, Summary string }](t, out)
	if len(entries) != 2 || entries[0].Ref != "A-2" || entries[0].Summary != "patched the symlink" {
		t.Fatalf("entries = %+v, want two newest-first", entries)
	}

	out = mustRunCLI(t, activityCmd(), "list", "-k", "config", "-o", "plain")
	if strings.TrimSpace(out) != "A-1" {
		t.Errorf("config filter = %q, want A-1", out)
	}

	out = mustRunCLI(t, activityCmd(), "show", "-i", "A-1", "-o", "json")
	var one work.Activity
	if err := json.Unmarshal([]byte(out), &one); err != nil {
		t.Fatalf("show not JSON: %v", err)
	}
	if one.Kind != work.ActivityConfig {
		t.Errorf("A-1 = %+v", one)
	}
}

func TestActivityAddRejectsBadKind(t *testing.T) {
	useTempWorkDB(t)
	if _, err := runCLI(t, activityCmd(), "add", "-m", "x", "-k", "nope"); err == nil {
		t.Error("invalid kind should fail")
	}
}

func TestActivityListRejectsBadKindFilter(t *testing.T) {
	useTempWorkDB(t)
	if _, err := runCLI(t, activityCmd(), "list", "-k", "nope"); err == nil {
		t.Error("invalid kind filter should fail")
	}
}
