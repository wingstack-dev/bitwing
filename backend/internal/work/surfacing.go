package work

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// CheckCouldNotRun means the check never got to assert anything, so it is not a
// defect. CheckNeverRun is for readers only; a run may not report it.
const (
	CheckNeverRun    = "never run"
	CheckPassed      = "passed"
	CheckFailed      = "failed"
	CheckCouldNotRun = "could not run"
)

// CheckOutcomes lists the outcomes a run may report, best first.
var CheckOutcomes = []string{CheckPassed, CheckFailed, CheckCouldNotRun}

// SustainRuns is the fire threshold; BreachBudget is the second door, for a breach
// that flaps rather than persists. One clean run clears a finding; breaches survive.
const (
	SustainRuns  = 3
	BreachBudget = 10
)

// harnessPrefix is reserved, so a check cannot forge the verdict on its own health.
const harnessPrefix = "harness:"

// HarnessFingerprint names the finding raised against a check that keeps failing to run.
func HarnessFingerprint(source string) string { return harnessPrefix + source }

// RunReport is one execution of a check as reported to the ledger. An empty Outcome
// derives; a run that could not run says so explicitly and must carry a Reason.
type RunReport struct {
	Source   string         `json:"source"`
	Outcome  string         `json:"outcome"`
	Reason   string         `json:"reason,omitempty"`
	Findings []FindingInput `json:"findings"`
}

type CheckRun struct {
	ID       int64     `json:"id"`
	Source   string    `json:"source"`
	Outcome  string    `json:"outcome"`
	Reason   string    `json:"reason,omitempty"`
	Reported int       `json:"reported"`
	At       time.Time `json:"at"`
}

// CheckSource is a check's current health, including consecutive runs unable to run.
type CheckSource struct {
	Source     string    `json:"source"`
	Outcome    string    `json:"outcome"`
	Reason     string    `json:"reason,omitempty"`
	LastRunAt  time.Time `json:"last_run_at"`
	Runs       int       `json:"runs"`
	BlindRuns  int       `json:"blind_runs"`
	OpenIssues int       `json:"open_findings"`
}

// blindStreakWindow caps the trailing scan; only the comparison to SustainRuns matters.
const blindStreakWindow = 64

func normalizeOutcome(r RunReport) (string, error) {
	outcome := strings.TrimSpace(strings.ToLower(r.Outcome))
	reason := strings.TrimSpace(r.Reason)
	switch outcome {
	case "":
		if reason != "" {
			return "", errors.New("a reason belongs to a run that could not run; set outcome to \"could not run\"")
		}
		if len(r.Findings) > 0 {
			return CheckFailed, nil
		}
		return CheckPassed, nil
	case CheckCouldNotRun:
		if reason == "" {
			return "", errors.New("a run that could not run must say why")
		}
		if len(r.Findings) > 0 {
			return "", errors.New("a run that could not run has nothing to report; drop the findings or drop the outcome")
		}
		return CheckCouldNotRun, nil
	case CheckPassed:
		if len(r.Findings) > 0 {
			return "", errors.New("a run that reported findings did not pass; leave the outcome empty and let it derive")
		}
		return CheckPassed, nil
	case CheckFailed:
		if len(r.Findings) == 0 {
			return "", errors.New("a run that failed must report what failed; a check that never got that far could not run, and says so with a reason")
		}
		return CheckFailed, nil
	default:
		return "", fmt.Errorf("outcome %q: want one of %s", r.Outcome, strings.Join(CheckOutcomes, ", "))
	}
}

// RecordRun upserts what a completed run reported and resolves what it no longer
// reports; a run that could not run does neither, and SustainRuns of them raise a
// finding against the harness itself.
func (s *Store) RecordRun(ctx context.Context, report RunReport) (RecordResult, error) {
	return s.recordRun(ctx, report)
}

type preparedRunReport struct {
	source   string
	outcome  string
	reason   string
	findings []prepared
}

func prepareRunReport(report RunReport) (preparedRunReport, error) {
	source := strings.TrimSpace(report.Source)
	if source == "" {
		return preparedRunReport{}, errors.New("finding source is required")
	}
	outcome, err := normalizeOutcome(report)
	if err != nil {
		return preparedRunReport{}, err
	}
	prep, err := prepareFindings(report.Findings)
	if err != nil {
		return preparedRunReport{}, err
	}
	return preparedRunReport{
		source: source, outcome: outcome, reason: strings.TrimSpace(report.Reason), findings: prep,
	}, nil
}

func (s *Store) recordRun(ctx context.Context, report RunReport) (RecordResult, error) {
	prepared, err := prepareRunReport(report)
	if err != nil {
		return RecordResult{}, err
	}

	ts := now()
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return RecordResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := applyPreparedRun(ctx, tx, prepared, ts)
	if err != nil {
		return RecordResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return RecordResult{}, err
	}
	res.Sustained, err = s.countPromotable(ctx, prepared.source)
	if err != nil {
		return RecordResult{}, err
	}
	return res, nil
}

func applyPreparedRun(ctx context.Context, tx *sql.Tx, report preparedRunReport, ts string) (RecordResult, error) {
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO check_runs (source, outcome, reason, reported, at) VALUES (?, ?, ?, ?, ?)`,
		report.source, report.outcome, report.reason, len(report.findings), ts); err != nil {
		return RecordResult{}, err
	}

	res := RecordResult{Source: report.source, Outcome: report.outcome, Seen: len(report.findings)}
	if report.outcome == CheckCouldNotRun {
		blind, err := blindStreak(ctx, tx, report.source)
		if err != nil {
			return RecordResult{}, err
		}
		if blind >= SustainRuns {
			if err := upsertHarnessFinding(ctx, tx, report.source, report.reason, blind, ts, &res); err != nil {
				return RecordResult{}, err
			}
		}
	} else {
		for _, p := range report.findings {
			if err := upsertFinding(ctx, tx, report.source, p, ts, &res); err != nil {
				return RecordResult{}, err
			}
		}
		if err := resolveAbsent(ctx, tx, report.source, report.findings, ts, &res); err != nil {
			return RecordResult{}, err
		}
	}
	return res, nil
}

// rowQuerier is shared by *sql.DB and *sql.Tx, so a scan sees the same transaction's writes.
type rowQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Runs recorded in the same second share a timestamp, so blindStreak orders by id.
func blindStreak(ctx context.Context, q rowQuerier, source string) (int, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT outcome FROM check_runs WHERE source = ? ORDER BY id DESC LIMIT ?`,
		source, blindStreakWindow)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	n := 0
	for rows.Next() {
		var outcome string
		if err := rows.Scan(&outcome); err != nil {
			return 0, err
		}
		if outcome != CheckCouldNotRun {
			break
		}
		n++
	}
	return n, rows.Err()
}

func upsertHarnessFinding(ctx context.Context, tx *sql.Tx, source, reason string, blind int, ts string, res *RecordResult) error {
	fp := HarnessFingerprint(source)
	detail := fmt.Sprintf("%s has been unable to run for %d consecutive attempts. Most recently: %s\n\n"+
		"Nothing this check watches has been asserted since the streak began, so its findings are stale rather than clear.",
		source, blind, reason)
	p := prepared{
		fingerprint: fp,
		severity:    SeverityHigh,
		title:       fmt.Sprintf("%s could not run", source),
		detail:      detail,
	}
	// safety: the streak counts runs from before the finding existed, so it is promotable at once.
	return upsertWithStreak(ctx, tx, source, p, ts, blind, res)
}

func (s *Store) countPromotable(ctx context.Context, source string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM findings WHERE source = ? AND kind = 'check' AND status = ? AND (streak >= ? OR breaches >= ?)`,
		source, FindingOpen, SustainRuns, BreachBudget).Scan(&n)
	return n, err
}

// ListCheckSources returns every check that has recorded a run, most recently run first.
func (s *Store) ListCheckSources(ctx context.Context) ([]CheckSource, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT source, COUNT(*), MAX(id) FROM check_runs GROUP BY source`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	type head struct {
		source string
		runs   int
		lastID int64
	}
	var heads []head
	for rows.Next() {
		var h head
		if err := rows.Scan(&h.source, &h.runs, &h.lastID); err != nil {
			return nil, err
		}
		heads = append(heads, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]CheckSource, 0, len(heads))
	for _, h := range heads {
		var outcome, reason, at string
		if err := s.db.QueryRowContext(ctx,
			`SELECT outcome, reason, at FROM check_runs WHERE id = ?`, h.lastID).
			Scan(&outcome, &reason, &at); err != nil {
			return nil, err
		}
		blind, err := blindStreak(ctx, s.db, h.source)
		if err != nil {
			return nil, err
		}
		var open int
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM findings WHERE source = ? AND kind = 'check' AND status = ?`, h.source, FindingOpen).
			Scan(&open); err != nil {
			return nil, err
		}
		out = append(out, CheckSource{
			Source:     h.source,
			Outcome:    outcome,
			Reason:     reason,
			LastRunAt:  parseTime(at),
			Runs:       h.runs,
			BlindRuns:  blind,
			OpenIssues: open,
		})
	}
	slices.SortStableFunc(out, func(a, b CheckSource) int {
		if !a.LastRunAt.Equal(b.LastRunAt) {
			return b.LastRunAt.Compare(a.LastRunAt)
		}
		return strings.Compare(a.Source, b.Source)
	})
	return out, nil
}

// ListCheckRuns returns a source's recorded runs, newest first.
func (s *Store) ListCheckRuns(ctx context.Context, source string, limit int) ([]CheckRun, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, source, outcome, reason, reported, at FROM check_runs
		 WHERE source = ? ORDER BY id DESC LIMIT ?`, source, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]CheckRun, 0, limit)
	for rows.Next() {
		var r CheckRun
		var at string
		if err := rows.Scan(&r.ID, &r.Source, &r.Outcome, &r.Reason, &r.Reported, &at); err != nil {
			return nil, err
		}
		r.At = parseTime(at)
		out = append(out, r)
	}
	return out, rows.Err()
}
