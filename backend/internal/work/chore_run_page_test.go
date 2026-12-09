package work

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func seedChoreRunPages(t *testing.T, s *Store, count int) {
	t.Helper()
	addChore(t, s, Chore{Name: "history", Prompt: "standing prompt", Executor: "codex", Cadence: "1d", Enabled: true})
	_, err := s.db.Exec(`WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<?)
 INSERT INTO chore_runs(chore_name,status,holder,executor,cadence,prompt,contract_json,report,started_at,completed_at)
 SELECT name,'succeeded','fixture',executor,cadence,printf('%4000s','historical prompt'),contract_json,printf('%4000s','historical report'),'2026-09-01T00:00:00Z','2026-09-01T00:00:01Z' FROM chores,n WHERE name='history'`, count)
	if err != nil {
		t.Fatal(err)
	}
}

func TestChoreRunPagesTraverseWithoutNewClaimsShiftingRows(t *testing.T) {
	s := openTestStore(t)
	seedChoreRunPages(t, s, 125)
	first, err := s.PageChoreRuns(t.Context(), ChoreRunPageFilter{Chore: "history"})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Runs) != 50 || first.Total != 125 || first.Pages != 3 {
		t.Fatalf("first=%+v", first)
	}
	run, err := s.ClaimChore(t.Context(), "history", "new-holder")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int64]bool{}
	last := int64(126)
	for page := 1; page <= 3; page++ {
		got, err := s.PageChoreRuns(t.Context(), ChoreRunPageFilter{Chore: "history", Page: page, Snapshot: first.Snapshot})
		if err != nil {
			t.Fatal(err)
		}
		if got.Total != 125 {
			t.Fatalf("total=%d", got.Total)
		}
		for _, row := range got.Runs {
			if seen[row.ID] || row.ID >= last {
				t.Fatalf("duplicate/order: %d", row.ID)
			}
			last = row.ID
			seen[row.ID] = true
			if row.Schedule.Expression != "1d" {
				t.Fatalf("schedule=%+v", row.Schedule)
			}
		}
	}
	if len(seen) != 125 || seen[run.ID] {
		t.Fatalf("traversal=%d", len(seen))
	}
	latest, err := s.PageChoreRuns(t.Context(), ChoreRunPageFilter{Chore: "history"})
	if err != nil {
		t.Fatal(err)
	}
	if latest.Total != 126 || latest.Runs[0].CompletedAt != nil {
		t.Fatalf("running=%+v", latest.Runs[0])
	}
	full, err := s.GetChoreRun(t.Context(), 1)
	if err != nil || len(full.Prompt) != 4000 || len(full.Report) != 4000 {
		t.Fatalf("detail lengths/error=%d,%d,%v", len(full.Prompt), len(full.Report), err)
	}
}

func TestChoreRunPageBoundsAndScopedTotals(t *testing.T) {
	s := openTestStore(t)
	seedChoreRunPages(t, s, 125)
	for _, f := range []ChoreRunPageFilter{{Limit: -1}, {Limit: 201}, {Snapshot: -1}} {
		if _, err := s.PageChoreRuns(t.Context(), f); err == nil {
			t.Fatalf("accepted %+v", f)
		}
	}
	page, err := s.PageChoreRuns(t.Context(), ChoreRunPageFilter{Chore: "history", Page: 999})
	if err != nil {
		t.Fatal(err)
	}
	if page.Page != 3 || len(page.Runs) != 25 {
		t.Fatalf("clamp=%+v", page)
	}
	empty, err := s.PageChoreRuns(t.Context(), ChoreRunPageFilter{Chore: "missing"})
	if err != nil || empty.Total != 0 || empty.Pages != 1 || len(empty.Runs) != 0 {
		t.Fatalf("empty=%+v %v", empty, err)
	}
}

func TestChoreRunPagePayloadDoesNotGrowWithHistory(t *testing.T) {
	for _, count := range []int{125, 2500} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			s := openTestStore(t)
			seedChoreRunPages(t, s, count)
			before := time.Now()
			runs, err := s.ListChoreRuns(t.Context(), "history")
			if err != nil {
				t.Fatal(err)
			}
			oldTime := time.Since(before)
			oldBody, err := json.Marshal(runs)
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			page, err := s.PageChoreRuns(t.Context(), ChoreRunPageFilter{Chore: "history"})
			if err != nil {
				t.Fatal(err)
			}
			elapsed := time.Since(start)
			body, err := json.Marshal(page)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("history=%d before_bytes=%d after_bytes=%d before=%s after=%s rows=%d", count, len(oldBody), len(body), oldTime, elapsed, len(page.Runs))
			if len(body) > 20000 || len(page.Runs) != 50 {
				t.Fatalf("unbounded payload rows=%d bytes=%d", len(page.Runs), len(body))
			}
		})
	}
}
