package work

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestAddFindingDefaultsAndStableFingerprint(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	f, err := s.AddFinding(ctx, ManualFinding{
		Kind:    "docs-drift",
		Message: "serve page names the old port\nthe drift check misses it",
		Labels:  []string{"Docs", "serve"},
		Repo:    "bitwing",
	})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if f.Kind != "docs-drift" || f.Status != FindingOpen || f.Severity != SeverityMedium || f.Source != FindingSourceManual {
		t.Errorf("finding = %+v, want open medium manual docs-drift", f)
	}
	if f.Title != "serve page names the old port" || f.Detail != "the drift check misses it" {
		t.Errorf("title/detail = %q / %q", f.Title, f.Detail)
	}
	if !strings.HasPrefix(f.Fingerprint, "manual:docs-drift:") {
		t.Errorf("fingerprint = %q, want manual:docs-drift: prefix", f.Fingerprint)
	}
	if !slices.Equal(f.Labels, []string{"docs", "serve"}) {
		t.Errorf("labels = %v, want normalized [docs serve]", f.Labels)
	}

	again, err := s.AddFinding(ctx, ManualFinding{
		Kind:    "docs-drift",
		Message: "serve page names the old port\nthe drift check misses it",
		Repo:    "bitwing",
	})
	if err != nil {
		t.Fatalf("re-add: %v", err)
	}
	if again.ID != f.ID || again.Breaches != f.Breaches+1 {
		t.Errorf("re-add = id %d breaches %d, want id %d breaches %d", again.ID, again.Breaches, f.ID, f.Breaches+1)
	}
	if all := listAll(t, s); len(all) != 1 {
		t.Errorf("ledger has %d findings, want 1", len(all))
	}
}

func TestAddFindingValidates(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if _, err := s.AddFinding(ctx, ManualFinding{Kind: "bug"}); err == nil {
		t.Error("missing message should fail")
	}
	if _, err := s.AddFinding(ctx, ManualFinding{Message: "x"}); err == nil {
		t.Error("missing kind should fail")
	}
	if _, err := s.AddFinding(ctx, ManualFinding{Kind: "Not A Kind", Message: "x"}); err == nil {
		t.Error("kind with spaces should fail")
	}
	if _, err := s.AddFinding(ctx, ManualFinding{Kind: "bug", Message: "x", Severity: "urgent"}); err == nil {
		t.Error("invalid severity should fail")
	}
	if _, err := s.AddFinding(ctx, ManualFinding{Kind: "bug", Message: "x", Ticket: "BW-9999"}); err == nil {
		t.Error("missing ticket link should fail")
	}
	if _, err := s.AddFinding(ctx, ManualFinding{Kind: "bug", Message: "x", Source: "harness:sneaky"}); err == nil {
		t.Error("harness-prefixed source should be refused")
	}
	if _, err := s.AddFinding(ctx, ManualFinding{Kind: FindingKindCheck, Message: "x"}); err == nil {
		t.Error("manual check kind should be refused")
	}
}

func TestCheckCannotOverwriteManualFindingFingerprint(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	manual, err := s.AddFinding(ctx, ManualFinding{Kind: FindingKindFriction, Message: "unclear handoff"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordFindings(ctx, "audit", []FindingInput{{
		Fingerprint: manual.Fingerprint, Severity: SeverityCritical, Title: "overwrite",
	}}); err == nil {
		t.Fatal("check overwrote a manual finding fingerprint")
	}
	if _, err := s.RecordFindings(ctx, "audit", []FindingInput{{
		Fingerprint: "manual:invented", Title: "reserved namespace",
	}}); err == nil {
		t.Fatal("check accepted the manual fingerprint namespace")
	}
	unchanged, err := s.GetFinding(ctx, manual.ID)
	if err != nil {
		t.Fatal(err)
	}
	if unchanged.Kind != FindingKindFriction || unchanged.Title != manual.Title || unchanged.Severity != manual.Severity {
		t.Fatalf("manual finding changed: before=%+v after=%+v", manual, unchanged)
	}
}

func TestAddFindingCanonicalizesTicketLink(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	tk, err := s.CreateTicket(ctx, Ticket{Title: "host"})
	if err != nil {
		t.Fatalf("ticket: %v", err)
	}
	f, err := s.AddFinding(ctx, ManualFinding{Kind: "convention", Message: "x", Ticket: strings.ToLower(tk.Key)})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if f.LinkedTicket != tk.Key {
		t.Errorf("linked ticket = %q, want canonical %s", f.LinkedTicket, tk.Key)
	}
}

func TestCheckRunsDoNotResolveOrCountManualFindings(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	var manual Finding
	var err error
	for range BreachBudget {
		manual, err = s.AddFinding(ctx, ManualFinding{
			Kind: "friction", Message: "the check name was reused", Source: "security-review",
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	result, err := s.RecordFindings(ctx, "security-review", nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Sustained != 0 {
		t.Fatalf("clean check counted a manual finding as sustained: %+v", result)
	}
	manual, err = s.GetFinding(ctx, manual.ID)
	if err != nil {
		t.Fatal(err)
	}
	if manual.Status != FindingOpen || manual.Streak != 1 {
		t.Fatalf("clean check changed manual finding: %+v", manual)
	}
	sources, err := s.ListCheckSources(ctx)
	if err != nil || len(sources) != 1 {
		t.Fatalf("check sources = %+v, err = %v", sources, err)
	}
	if sources[0].OpenIssues != 0 {
		t.Fatalf("check health counted %d manual findings, want 0", sources[0].OpenIssues)
	}
}

func TestListFindingsFiltersByKindLabelRepoAndSource(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if _, err := s.AddFinding(ctx, ManualFinding{Kind: "security", Message: "token in log", Repo: "BitWing", Labels: []string{"auth"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddFinding(ctx, ManualFinding{Kind: "friction", Message: "slow gate", Source: "Session-Retry", Labels: []string{"tooling"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordFindings(ctx, "deps", []FindingInput{{Fingerprint: "dep:x", Title: "pin behind"}}); err != nil {
		t.Fatal(err)
	}

	check := func(name string, f FindingFilter, wantTitles ...string) {
		t.Helper()
		got, err := s.ListFindings(ctx, f)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		titles := make([]string, 0, len(got))
		for _, fnd := range got {
			titles = append(titles, fnd.Title)
		}
		slices.Sort(titles)
		slices.Sort(wantTitles)
		if !slices.Equal(titles, wantTitles) {
			t.Errorf("%s = %v, want %v", name, titles, wantTitles)
		}
	}
	check("kind=security", FindingFilter{Kind: "security"}, "token in log")
	check("kind csv", FindingFilter{Kind: "security,friction"}, "token in log", "slow gate")
	check("label=tooling", FindingFilter{Label: "tooling"}, "slow gate")
	check("repo=bitwing", FindingFilter{Repo: "bitwing"}, "token in log")
	check("repo=BitWing", FindingFilter{Repo: "BitWing"}, "token in log")
	check("source=session-retry", FindingFilter{Source: "session-retry"}, "slow gate")
	check("source=Session-Retry", FindingFilter{Source: "Session-Retry"}, "slow gate")
	check("exclude kind", FindingFilter{Kind: "-security"}, "pin behind", "slow gate")
	check("search", FindingFilter{Query: "slow -token"}, "slow gate")
	check("lone dash search", FindingFilter{Query: "-"}, "slow gate")
	check("no filter", FindingFilter{}, "token in log", "slow gate", "pin behind")
	check("bounded", FindingFilter{Limit: 1}, "pin behind")
	check("offset", FindingFilter{Limit: 1, Offset: 1}, "slow gate")
	check("offset without limit", FindingFilter{Offset: 1}, "slow gate", "token in log")

	facets, err := s.FindingFacets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	counts := make(map[string]int)
	for _, count := range facets["kind"] {
		counts[count.Value] = count.Count
	}
	if counts["check"] != 1 || counts["friction"] != 1 || counts["security"] != 1 {
		t.Errorf("kind facets = %+v", facets["kind"])
	}
	for _, facet := range []string{"repo", "source"} {
		for _, count := range facets[facet] {
			if count.Value != strings.ToLower(count.Value) {
				t.Errorf("%s facet = %+v", facet, count)
			}
		}
	}
}

func TestTicketTimelineIncludesEveryLinkedFindingKind(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	ticket, err := s.CreateTicket(ctx, Ticket{Title: "host"})
	if err != nil {
		t.Fatal(err)
	}
	finding, err := s.AddFinding(ctx, ManualFinding{
		Kind: "friction", Message: "unclear handoff\nowner was not named", Ticket: ticket.Key, Actor: "codex",
	})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := s.TicketTimeline(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range entries {
		if entry.Kind == TimelineFinding && entry.Finding != nil && entry.Finding.ID == finding.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("linked finding missing from timeline: %+v", entries)
	}
}

func TestFindingTicketSelectionAndFacet(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	first, err := s.CreateTicket(ctx, Ticket{Title: "first host"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateTicket(ctx, Ticket{Title: "second host"})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []ManualFinding{
		{Kind: "friction", Message: "first observation", Ticket: first.Key},
		{Kind: "bug", Message: "second observation", Ticket: second.Key},
	} {
		if _, err := s.AddFinding(ctx, item); err != nil {
			t.Fatal(err)
		}
	}

	assertTitles := func(filter string, want ...string) {
		t.Helper()
		got, err := s.ListFindings(ctx, FindingFilter{Ticket: filter})
		if err != nil {
			t.Fatal(err)
		}
		titles := make([]string, 0, len(got))
		for _, finding := range got {
			titles = append(titles, finding.Title)
		}
		slices.Sort(titles)
		slices.Sort(want)
		if !slices.Equal(titles, want) {
			t.Fatalf("ticket %q = %v, want %v", filter, titles, want)
		}
	}
	assertTitles(strings.ToLower(first.Key)+","+strings.ToLower(second.Key), "first observation", "second observation")
	assertTitles("-"+strings.ToLower(first.Key), "second observation")
}

func TestFrictionTableMigratesIntoFindingsThenDrops(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if _, err := s.db.ExecContext(ctx, `CREATE TABLE frictions (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		message TEXT NOT NULL,
		kind TEXT NOT NULL DEFAULT 'other',
		source TEXT NOT NULL DEFAULT 'inflight',
		actor TEXT NOT NULL DEFAULT '',
		ticket TEXT NOT NULL DEFAULT '',
		session_id INTEGER,
		created_at TEXT NOT NULL
	)`); err != nil {
		t.Fatal(err)
	}
	ticket, err := s.CreateTicket(ctx, Ticket{Title: "host"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO frictions (message, kind, source, actor, ticket, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		"docs never mentioned the cache\nsecond line", "tooling", "retro", "codex", ticket.Key, "2026-01-02T03:04:05Z"); err != nil {
		t.Fatal(err)
	}
	// safety: A partial earlier migration must normalize its copy instead of
	// duplicating the same observation.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO findings
		(fingerprint, source, kind, severity, title, detail, status, actor, linked_ticket,
		 streak, breaches, first_seen, last_seen)
		VALUES ('friction:F-1', 'F-1', 'friction', 'medium', 'docs never mentioned the cache',
		'second line', 'open', 'codex', ?, 1, 1, '2026-01-02T03:04:05Z', '2026-01-02T03:04:05Z')`,
		ticket.Key); err != nil {
		t.Fatal(err)
	}

	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	findings, err := s.ListFindings(ctx, FindingFilter{Kind: FindingKindFriction, All: true})
	if err != nil || len(findings) != 1 {
		t.Fatalf("migrated findings = %+v, err = %v", findings, err)
	}
	finding := findings[0]
	if finding.Source != FindingSourceManual || finding.Title != "docs never mentioned the cache" ||
		finding.Detail != "second line" || finding.LinkedTicket != ticket.Key || finding.Actor != "codex" {
		t.Fatalf("migrated finding = %+v", finding)
	}
	wantLabels := []string{"retro", "tooling"}
	slices.Sort(finding.Labels)
	if !slices.Equal(finding.Labels, wantLabels) {
		t.Errorf("labels = %v, want %v", finding.Labels, wantLabels)
	}
	var tableCount int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'frictions'`).Scan(&tableCount); err != nil {
		t.Fatal(err)
	}
	if tableCount != 0 {
		t.Error("frictions table survived migration")
	}
	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatalf("second migration pass: %v", err)
	}
}

func TestMigrationTypesExistingCheckFindings(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO findings
		(fingerprint, source, kind, severity, title, status, first_seen, last_seen)
		VALUES ('check:old', 'check', '', 'medium', 'old check finding', 'open', ?, ?)`, now(), now()); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	findings, err := s.ListFindings(ctx, FindingFilter{Kind: "check"})
	if err != nil || len(findings) != 1 || findings[0].Kind != "check" {
		t.Fatalf("typed check findings = %+v, err = %v", findings, err)
	}
}

func TestPromoteCarriesBackLinkBothWays(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	f, err := s.AddFinding(ctx, ManualFinding{Kind: "bug", Message: "off-by-one in drain", Repo: "bitwing", Labels: []string{"queue"}})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	fnd, tk, err := s.PromoteFindingToTicket(ctx, f.ID, "", "", true)
	if err != nil {
		t.Fatalf("promote: %v", err)
	}
	if fnd.TicketKey != tk.Key {
		t.Errorf("finding ticket link = %q, want %s", fnd.TicketKey, tk.Key)
	}
	if !strings.Contains(tk.Body, "finding #") {
		t.Errorf("ticket body %q carries no back-link to the finding", tk.Body)
	}
	if tk.Repo != "bitwing" {
		t.Errorf("ticket repo = %q, want the finding's repo", tk.Repo)
	}
	if !slices.Contains(tk.Labels, "queue") {
		t.Errorf("ticket labels = %v, want the finding's labels carried over", tk.Labels)
	}
	byTicket, err := s.ListFindings(ctx, FindingFilter{Query: strings.ToLower(tk.Key), All: true})
	if err != nil || len(byTicket) != 1 || byTicket[0].ID != f.ID {
		t.Errorf("search by promoted ticket = %+v, err = %v", byTicket, err)
	}
}
