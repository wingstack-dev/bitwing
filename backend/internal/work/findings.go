package work

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Finding statuses. A finding is born open; wont_fix is durable and never
// re-litigated on later runs.
const (
	FindingOpen     = "open"
	FindingPromoted = "promoted"
	FindingWontFix  = "wont_fix"
	FindingResolved = "resolved"
)

var FindingStatuses = []string{FindingOpen, FindingPromoted, FindingWontFix, FindingResolved}

// ErrFindingNotFound reports that a finding id names no row. Its text reads as
// the tail of the message that wraps it; match it with errors.Is rather than on
// that text.
var ErrFindingNotFound = errors.New("not found")

// Finding severities, most severe first.
const (
	SeverityCritical = "critical"
	SeverityHigh     = "high"
	SeverityMedium   = "medium"
	SeverityLow      = "low"
)

var Severities = []string{SeverityCritical, SeverityHigh, SeverityMedium, SeverityLow}

// Finding is one entry in the audit ledger, keyed by a stable fingerprint so
// re-runs update rather than duplicate it. Streak counts consecutive reporting
// runs and drops to zero the moment one does not; Breaches counts every run
// that ever reported it and never drops.
type Finding struct {
	ID          int64  `json:"id"`
	Fingerprint string `json:"fingerprint"`
	Source      string `json:"source"`
	// Kind classes the observation (friction, security, docs-drift, ...).
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Detail   string `json:"detail,omitempty"`
	Status   string `json:"status"`
	Repo     string `json:"repo,omitempty"`
	Actor    string `json:"actor,omitempty"`
	// LinkedTicket is the ticket this finding arose under; TicketKey is the one
	// promotion minted.
	LinkedTicket string `json:"linked_ticket,omitempty"`
	// Labels are normalized lowercase, like ticket labels.
	Labels        []string  `json:"labels,omitempty"`
	TicketKey     string    `json:"ticket,omitempty"`
	DismissReason string    `json:"dismiss_reason,omitempty"`
	Streak        int       `json:"streak"`
	Breaches      int       `json:"breaches"`
	FirstSeen     time.Time `json:"first_seen"`
	LastSeen      time.Time `json:"last_seen"`
}

// Promotable reports whether a finding has earned a place on the board:
// SustainRuns consecutive runs, or BreachBudget reports in total.
func (f Finding) Promotable() bool {
	return f.Streak >= SustainRuns || f.Breaches >= BreachBudget
}

type FindingInput struct {
	Fingerprint string `json:"fingerprint"`
	Severity    string `json:"severity"`
	Title       string `json:"title"`
	Detail      string `json:"detail"`
}

// RecordResult summarizes what one audit run changed in the ledger. Sustained
// counts this source's open findings that have since earned a ticket.
type RecordResult struct {
	Source    string `json:"source"`
	Outcome   string `json:"outcome"`
	Seen      int    `json:"seen"`
	New       int    `json:"new"`
	Updated   int    `json:"updated"`
	Reopened  int    `json:"reopened"`
	Resolved  int    `json:"resolved"`
	Sustained int    `json:"sustained"`
}

func validateSeverity(sev string) (string, error) {
	sev = strings.TrimSpace(strings.ToLower(sev))
	if sev == "" {
		return SeverityMedium, nil
	}
	if err := validateOneOf("severity", sev, Severities); err != nil {
		return "", err
	}
	return sev, nil
}

// RecordFindings applies one completed audit run in a single transaction,
// resolving this source's open findings the run did not report. Only call it
// for a run that actually ran; a check that could not run must use RecordRun.
func (s *Store) RecordFindings(ctx context.Context, source string, inputs []FindingInput) (RecordResult, error) {
	return s.RecordRun(ctx, RunReport{Source: source, Findings: inputs})
}

type prepared struct {
	fingerprint, severity, title, detail string
}

// prepareFindings validates every input before any write, so a bad batch is
// rejected whole, and collapses repeats of a fingerprint to the last one
// reported -- counted individually, repeats within one run would walk a finding
// to the sustain threshold inside a single execution.
func prepareFindings(inputs []FindingInput) ([]prepared, error) {
	prep := make([]prepared, 0, len(inputs))
	seen := make(map[string]int, len(inputs))
	for i, in := range inputs {
		fp := strings.TrimSpace(in.Fingerprint)
		if fp == "" {
			return nil, fmt.Errorf("finding %d: fingerprint is required", i)
		}
		if strings.HasPrefix(fp, harnessPrefix) {
			return nil, fmt.Errorf("finding %s: the %q prefix is reserved for the ledger's verdict on a check itself", fp, harnessPrefix)
		}
		if strings.HasPrefix(fp, "manual:") {
			return nil, fmt.Errorf("finding %s: the %q prefix is reserved for findings entered by hand", fp, "manual:")
		}
		title := strings.TrimSpace(in.Title)
		if title == "" {
			return nil, fmt.Errorf("finding %s: title is required", fp)
		}
		sev, err := validateSeverity(in.Severity)
		if err != nil {
			return nil, fmt.Errorf("finding %s: %w", fp, err)
		}
		p := prepared{fp, sev, title, in.Detail}
		if at, dup := seen[fp]; dup {
			prep[at] = p
			continue
		}
		seen[fp] = len(prep)
		prep = append(prep, p)
	}
	return prep, nil
}

func upsertFinding(ctx context.Context, tx *sql.Tx, source string, p prepared, ts string, res *RecordResult) error {
	return upsertWithStreak(ctx, tx, source, p, ts, 0, res)
}

// upsertWithStreak advances the stored streak by one run when streak is zero;
// a positive streak overrides it instead.
func upsertWithStreak(ctx context.Context, tx *sql.Tx, source string, p prepared, ts string, streak int, res *RecordResult) error {
	var kind, storedSource, status string
	var prevStreak, prevBreaches int
	err := tx.QueryRowContext(ctx,
		`SELECT kind, source, status, streak, breaches FROM findings WHERE fingerprint = ?`, p.fingerprint).
		Scan(&kind, &storedSource, &status, &prevStreak, &prevBreaches)
	if errors.Is(err, sql.ErrNoRows) {
		first := streak
		if first == 0 {
			first = 1
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO findings (fingerprint, source, kind, severity, title, detail, status, streak, breaches, first_seen, last_seen)
			 VALUES (?, ?, 'check', ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.fingerprint, source, p.severity, p.title, p.detail, FindingOpen, first, first, ts, ts); err != nil {
			return err
		}
		res.New++
		return nil
	}
	if err != nil {
		return err
	}
	if kind != FindingKindCheck {
		return fmt.Errorf("finding fingerprint %q belongs to kind %q; a check cannot overwrite it", p.fingerprint, kind)
	}
	if storedSource != source {
		return fmt.Errorf("finding fingerprint %q belongs to source %q; source %q cannot overwrite it", p.fingerprint, storedSource, source)
	}
	newStatus := status
	if status == FindingResolved {
		newStatus = FindingOpen
		res.Reopened++
	} else {
		res.Updated++
	}
	next := prevStreak + 1
	if streak > 0 {
		next = streak
	}
	_, err = tx.ExecContext(ctx,
		`UPDATE findings SET severity = ?, title = ?, detail = ?, status = ?, streak = ?, breaches = ?, last_seen = ?
		 WHERE fingerprint = ?`,
		p.severity, p.title, p.detail, newStatus, next, prevBreaches+1, ts, p.fingerprint)
	return err
}

// resolveAbsent closes the source's open findings this run did not report.
// Absence is decided on the reported fingerprints, not last_seen: same-second
// runs share a timestamp string.
func resolveAbsent(ctx context.Context, tx *sql.Tx, source string, prep []prepared, ts string, res *RecordResult) error {
	args := []any{FindingResolved, ts, source, FindingOpen, "check"}
	absent := `UPDATE findings SET status = ?, streak = 0, last_seen = ? WHERE source = ? AND status = ? AND kind = ?`
	if len(prep) > 0 {
		marks := strings.Repeat("?, ", len(prep))
		absent += ` AND fingerprint NOT IN (` + marks[:len(marks)-2] + `)`
		for _, p := range prep {
			args = append(args, p.fingerprint)
		}
	}
	r, err := tx.ExecContext(ctx, absent, args...)
	if err != nil {
		return err
	}
	n, _ := r.RowsAffected()
	res.Resolved = int(n)
	return nil
}

// FindingFilter narrows ListFindings. Empty string fields mean "any" and accept
// comma-separated lists. Terminal findings are hidden unless Status or All
// surfaces them.
type FindingFilter struct {
	Source   string
	Kind     string
	Label    string
	Repo     string
	Severity string
	Status   string
	Query    string
	// Ticket matches the entry-time context link, not the promotion target.
	Ticket    string
	All       bool
	Sustained bool
	Limit     int
	Offset    int
	// AfterSeverity and AfterID form a cursor in severity-first, newest-first order.
	AfterSeverity string
	AfterID       int64
}

type FindingFacetCount struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// FindingFacets returns global option counts without shipping the finding
// corpus. The dashboard combines this compact index with paginated rows.
func (s *Store) FindingFacets(ctx context.Context) (map[string][]FindingFacetCount, error) {
	result := make(map[string][]FindingFacetCount, 6)
	for _, facet := range []struct {
		name, query string
	}{
		{"kind", `SELECT kind, COUNT(*) FROM findings WHERE kind != '' GROUP BY kind ORDER BY kind`},
		{"severity", `SELECT severity, COUNT(*) FROM findings WHERE severity != '' GROUP BY severity ORDER BY severity`},
		{"status", `SELECT status, COUNT(*) FROM findings WHERE status != '' GROUP BY status ORDER BY status`},
		{"repo", `SELECT lower(repo), COUNT(*) FROM findings WHERE repo != '' GROUP BY lower(repo) ORDER BY lower(repo)`},
		{"source", `SELECT lower(source), COUNT(*) FROM findings WHERE source != '' GROUP BY lower(source) ORDER BY lower(source)`},
		{"label", `SELECT label, COUNT(*) FROM finding_labels GROUP BY label ORDER BY label`},
	} {
		rows, err := s.db.QueryContext(ctx, facet.query)
		if err != nil {
			return nil, err
		}
		counts := []FindingFacetCount{}
		for rows.Next() {
			var count FindingFacetCount
			if err := rows.Scan(&count.Value, &count.Count); err != nil {
				_ = rows.Close()
				return nil, err
			}
			counts = append(counts, count)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		result[facet.name] = counts
	}
	return result, nil
}

// ListFindings returns matches most severe first, newest within a severity.
func (s *Store) ListFindings(ctx context.Context, f FindingFilter) ([]Finding, error) {
	var conds []string
	var args []any
	addSelection := func(col, csv string) {
		vals := splitCSV(csv)
		if len(vals) == 0 {
			return
		}
		include := make([]string, 0, len(vals))
		exclude := make([]string, 0, len(vals))
		for _, v := range vals {
			v = strings.ToLower(v)
			if strings.HasPrefix(v, "-") && len(v) > 1 {
				exclude = append(exclude, strings.TrimPrefix(v, "-"))
			} else {
				include = append(include, v)
			}
		}
		if len(include) > 0 {
			marks := strings.Repeat("?, ", len(include))
			conds = append(conds, `LOWER(`+col+`) IN (`+marks[:len(marks)-2]+`)`)
			for _, v := range include {
				args = append(args, v)
			}
		}
		if len(exclude) > 0 {
			marks := strings.Repeat("?, ", len(exclude))
			conds = append(conds, `LOWER(`+col+`) NOT IN (`+marks[:len(marks)-2]+`)`)
			for _, v := range exclude {
				args = append(args, v)
			}
		}
	}
	addSelection("source", f.Source)
	addSelection("kind", f.Kind)
	addSelection("repo", f.Repo)
	addSelection("severity", f.Severity)
	if f.Status != "" {
		addSelection("status", f.Status)
	}
	hasIncludedStatus := false
	for _, status := range splitCSV(f.Status) {
		if !strings.HasPrefix(status, "-") {
			hasIncludedStatus = true
			break
		}
	}
	if !f.All && !hasIncludedStatus {
		conds = append(conds, `status NOT IN ('resolved', 'wont_fix')`)
	}
	if labels := splitCSV(f.Label); len(labels) > 0 {
		var include, exclude []string
		for _, l := range labels {
			l = strings.ToLower(l)
			if strings.HasPrefix(l, "-") && len(l) > 1 {
				exclude = append(exclude, strings.TrimPrefix(l, "-"))
			} else {
				include = append(include, l)
			}
		}
		if len(include) > 0 {
			marks := strings.Repeat("?, ", len(include))
			conds = append(conds, `id IN (SELECT finding_id FROM finding_labels WHERE label IN (`+marks[:len(marks)-2]+`))`)
			for _, l := range include {
				args = append(args, l)
			}
		}
		if len(exclude) > 0 {
			marks := strings.Repeat("?, ", len(exclude))
			conds = append(conds, `id NOT IN (SELECT finding_id FROM finding_labels WHERE label IN (`+marks[:len(marks)-2]+`))`)
			for _, l := range exclude {
				args = append(args, l)
			}
		}
	}
	if tickets := splitCSV(f.Ticket); len(tickets) > 0 {
		canonical := make([]string, 0, len(tickets))
		for _, ticket := range tickets {
			excluded := strings.HasPrefix(ticket, "-") && len(ticket) > 1
			key := ticket
			if excluded {
				key = ticket[1:]
			}
			id, err := ParseTicketKey(key)
			if err != nil {
				return nil, err
			}
			prefix := ""
			if excluded {
				prefix = "-"
			}
			canonical = append(canonical, prefix+TicketKey(id))
		}
		addSelection("linked_ticket", strings.Join(canonical, ","))
	}
	if f.Sustained {
		conds = append(conds, `(streak >= ? OR breaches >= ?)`)
		args = append(args, SustainRuns, BreachBudget)
	}
	keyPrefix := ""
	if strings.TrimSpace(f.Query) != "" {
		var err error
		keyPrefix, err = s.KeyPrefix(ctx)
		if err != nil {
			return nil, err
		}
	}
	searchable := `lower(title || ' ' || detail || ' ' || kind || ' ' || source || ' ' || repo || ' ' || actor || ' ' || fingerprint || ' ' || linked_ticket || ' ' || CASE WHEN ticket_id IS NULL THEN '' ELSE ? || '-' || ticket_id END || ' ' || coalesce((SELECT group_concat(label, ' ') FROM finding_labels WHERE finding_id = findings.id), ''))`
	for raw := range strings.FieldsSeq(strings.ToLower(f.Query)) {
		negate := strings.HasPrefix(raw, "-") && len(raw) > 1
		term := raw
		if negate {
			term = raw[1:]
		}
		condition := `instr(` + searchable + `, ?) > 0`
		if negate {
			condition = `instr(` + searchable + `, ?) = 0`
		}
		conds = append(conds, condition)
		args = append(args, keyPrefix, term)
	}
	severityOrder := `CASE severity
		WHEN 'critical' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 WHEN 'low' THEN 3 ELSE 4 END`
	if f.AfterID > 0 {
		cursorOrder, ok := map[string]int{"critical": 0, "high": 1, "medium": 2, "low": 3}[f.AfterSeverity]
		if !ok {
			return nil, fmt.Errorf("finding cursor severity %q is invalid", f.AfterSeverity)
		}
		conds = append(conds, `(`+severityOrder+` > ? OR (`+severityOrder+` = ? AND id < ?))`)
		args = append(args, cursorOrder, cursorOrder, f.AfterID)
	}
	q := `SELECT ` + findingColumns + ` FROM findings`
	if len(conds) > 0 {
		q += ` WHERE ` + strings.Join(conds, ` AND `)
	}
	q += ` ORDER BY ` + severityOrder + `, id DESC`
	if f.Limit > 0 {
		q += ` LIMIT ? OFFSET ?`
		args = append(args, f.Limit, max(f.Offset, 0))
	} else if f.Offset > 0 {
		q += ` LIMIT -1 OFFSET ?`
		args = append(args, f.Offset)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]Finding, 0)
	for rows.Next() {
		fnd, err := scanFinding(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, fnd)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.attachFindingLabels(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// attachFindingLabels must be called only after every prior result set is
// drained; the store holds a single connection.
func (s *Store) attachFindingLabels(ctx context.Context, findings []Finding) error {
	if len(findings) == 0 {
		return nil
	}
	byID := make(map[int64]int, len(findings))
	marks := make([]string, 0, len(findings))
	args := make([]any, 0, len(findings))
	for i := range findings {
		byID[findings[i].ID] = i
		marks = append(marks, "?")
		args = append(args, findings[i].ID)
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT finding_id, label FROM finding_labels
		 WHERE finding_id IN (`+strings.Join(marks, ", ")+`) ORDER BY finding_id, label`, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var label string
		if err := rows.Scan(&id, &label); err != nil {
			return err
		}
		if i, ok := byID[id]; ok {
			findings[i].Labels = append(findings[i].Labels, label)
		}
	}
	return rows.Err()
}

const findingColumns = `id, fingerprint, source, kind, severity, title, detail, status, repo, actor, linked_ticket, ticket_id, dismiss_reason, streak, breaches, first_seen, last_seen`

func (s *Store) GetFinding(ctx context.Context, id int64) (Finding, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+findingColumns+` FROM findings WHERE id = ?`, id)
	fnd, err := scanFinding(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Finding{}, fmt.Errorf("finding %d %w", id, ErrFindingNotFound)
	}
	if err != nil {
		return Finding{}, err
	}
	labels := []Finding{fnd}
	if err := s.attachFindingLabels(ctx, labels); err != nil {
		return Finding{}, err
	}
	return labels[0], nil
}

// PromoteFindingToTicket mints a ticket from an open finding and links them,
// returning both. Empty priority or repo default from the finding. This is the
// single path from the ledger to the board, shared by the CLI and HTTP surfaces.
func (s *Store) PromoteFindingToTicket(ctx context.Context, id int64, priority, repo string, force bool) (Finding, Ticket, error) {
	fnd, err := s.GetFinding(ctx, id)
	if err != nil {
		return Finding{}, Ticket{}, err
	}
	if fnd.Status != FindingOpen {
		return Finding{}, Ticket{}, fmt.Errorf("finding %d is %s; only open findings can be promoted", id, fnd.Status)
	}
	if !force && !fnd.Promotable() {
		return Finding{}, Ticket{}, notSustained(fnd)
	}
	if strings.TrimSpace(priority) == "" {
		priority = PriorityForSeverity(fnd.Severity)
	}
	if strings.TrimSpace(repo) == "" {
		repo = fnd.Repo
	}
	t, state, err := s.prepareTicket(ctx, Ticket{
		Title:    fnd.Title,
		Body:     promotedBody(fnd),
		Priority: priority,
		Repo:     repo,
		Labels:   fnd.Labels,
	})
	if err != nil {
		return Finding{}, Ticket{}, err
	}
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return Finding{}, Ticket{}, err
	}
	defer func() { _ = tx.Rollback() }()
	tid, err := insertTicket(ctx, tx, t, state, 0)
	if err != nil {
		return Finding{}, Ticket{}, err
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE findings SET status = ?, ticket_id = ?, last_seen = ? WHERE id = ? AND status = ?`,
		FindingPromoted, tid, now(), id, FindingOpen)
	if err != nil {
		return Finding{}, Ticket{}, err
	}
	if changed, err := res.RowsAffected(); err != nil {
		return Finding{}, Ticket{}, err
	} else if changed != 1 {
		return Finding{}, Ticket{}, fmt.Errorf("finding %d is no longer open", id)
	}
	if err := tx.Commit(); err != nil {
		return Finding{}, Ticket{}, err
	}
	fnd, err = s.GetFinding(ctx, id)
	if err != nil {
		return Finding{}, Ticket{}, err
	}
	t, err = s.GetTicket(ctx, tid)
	if err != nil {
		return Finding{}, Ticket{}, err
	}
	return fnd, t, nil
}

func notSustained(f Finding) error {
	return fmt.Errorf("finding %d has not earned a ticket: sustain %d/%d consecutive runs, budget %d/%d breaches\n"+
		"  it stays in the ledger until one of those is met; pass --force to file it anyway",
		f.ID, f.Streak, SustainRuns, f.Breaches, BreachBudget)
}

func PriorityForSeverity(sev string) string {
	switch sev {
	case SeverityCritical, SeverityHigh:
		return "P1"
	case SeverityLow:
		return "P3"
	default:
		return "P2"
	}
}

func promotedBody(f Finding) string {
	var b strings.Builder
	if f.Detail != "" {
		b.WriteString(f.Detail)
		b.WriteString("\n\n")
	}
	fmt.Fprintf(&b, "Promoted from %s finding #%d (source %s).", f.Severity, f.ID, f.Source)
	return b.String()
}

// DismissFinding marks an open or resolved finding wont_fix; the reason is
// required.
func (s *Store) DismissFinding(ctx context.Context, id int64, reason string) (Finding, error) {
	if strings.TrimSpace(reason) == "" {
		return Finding{}, errors.New("a reason for dismissing is required")
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE findings SET status = ?, dismiss_reason = ?, last_seen = ?
		 WHERE id = ? AND status IN (?, ?)`,
		FindingWontFix, reason, now(), id, FindingOpen, FindingResolved)
	if err != nil {
		return Finding{}, err
	}
	changed, err := res.RowsAffected()
	if err != nil {
		return Finding{}, err
	}
	if changed != 1 {
		fnd, getErr := s.GetFinding(ctx, id)
		if getErr != nil {
			return Finding{}, getErr
		}
		return Finding{}, fmt.Errorf("finding %d is %s; cannot dismiss", id, fnd.Status)
	}
	return s.GetFinding(ctx, id)
}

func scanFinding(row rowScanner) (Finding, error) {
	var f Finding
	var ticketID sql.NullInt64
	var first, last string
	if err := row.Scan(&f.ID, &f.Fingerprint, &f.Source, &f.Kind, &f.Severity, &f.Title, &f.Detail,
		&f.Status, &f.Repo, &f.Actor, &f.LinkedTicket, &ticketID, &f.DismissReason, &f.Streak, &f.Breaches, &first, &last); err != nil {
		return Finding{}, err
	}
	if ticketID.Valid {
		f.TicketKey = TicketKey(ticketID.Int64)
	}
	f.FirstSeen = parseTime(first)
	f.LastSeen = parseTime(last)
	return f, nil
}
