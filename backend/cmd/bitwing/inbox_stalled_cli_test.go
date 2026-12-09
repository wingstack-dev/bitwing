package main

import (
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func backdateCLIRuns(t *testing.T, idle time.Duration) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+work.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`UPDATE checklist_runs SET updated_at=?`, time.Now().Add(-idle).UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
}

func TestInfoLeadsNextStepsWithStalledRunsOnlyWhenOneIsStalled(t *testing.T) {
	useTempWorkDB(t)
	const stalledStep = "bitwing workflow runs -s in_progress"
	info := func() infoReport {
		t.Helper()
		var report infoReport
		if err := json.Unmarshal([]byte(mustRunCLI(t, infoCmd(), "-o", "json")), &report); err != nil {
			t.Fatal(err)
		}
		return report
	}

	publishCLIChecklist(t)
	mustRunCLI(t, workflowCmd(), "start", "--name", "release-check", "--title", "Release v1", "-o", "json")
	quiet := info()
	if quiet.StalledRuns != 0 {
		t.Fatalf("stalled_runs = %d for a fresh run", quiet.StalledRuns)
	}
	for _, step := range quiet.NextSteps {
		if step.Command == stalledStep {
			t.Fatalf("info offers %q with nothing stalled", stalledStep)
		}
	}

	backdateCLIRuns(t, 4*24*time.Hour)
	report := info()
	if report.StalledRuns != 1 {
		t.Fatalf("stalled_runs = %d, want 1", report.StalledRuns)
	}
	if report.NextSteps[0].Command != stalledStep || report.NextSteps[0].Purpose != "1 workflow run in progress with no event for more than 3 days" {
		t.Fatalf("first next step = %+v, want the stalled-run listing", report.NextSteps[0])
	}
}

func TestInboxShowsAStalledRunByItsRunKey(t *testing.T) {
	useTempWorkDB(t)
	publishCLIChecklist(t)
	mustRunCLI(t, workflowCmd(), "start", "--name", "release-check", "--title", "Release v1", "-o", "json")
	backdateCLIRuns(t, 4*24*time.Hour)

	out := mustRunCLI(t, inboxCmd(), "-o", "json")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 {
		t.Fatalf("inbox json = %q, want a summary and one row", out)
	}
	var row work.AttentionItem
	if err := json.Unmarshal([]byte(lines[1]), &row); err != nil {
		t.Fatal(err)
	}
	if row.Kind != work.AwaitStalled || row.Run != "WR-1" || row.Detail != "check pending, idle 4d" || row.Action != "bitwing workflow next --run WR-1" {
		t.Fatalf("stalled row = %+v", row)
	}
	if plain := mustRunCLI(t, inboxCmd(), "-o", "plain"); plain != "stalled\tWR-1\tbitwing workflow next --run WR-1\n" {
		t.Fatalf("plain inbox = %q", plain)
	}
	if pretty := mustRunCLI(t, inboxCmd(), "-o", "pretty"); !strings.Contains(pretty, "check pending, idle 4d") {
		t.Fatalf("pretty inbox omits the unfinished step:\n%s", pretty)
	}
}
