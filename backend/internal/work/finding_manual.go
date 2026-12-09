package work

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

const (
	FindingKindCheck    = "check"
	FindingKindFriction = "friction"
)

const FindingSourceManual = "manual"

// KnownFindingKinds documents the kinds the CLI names; the set is open, so a
// new class of observation never needs a schema change.
var KnownFindingKinds = []string{FindingKindFriction, "security", "docs-drift", "convention", "bug"}

// One observation entered by hand rather than reported by a check run. Kind
// and Message are required; Severity defaults to medium, Source to "manual".
type ManualFinding struct {
	Kind string
	// The first line becomes the finding's title, the rest its detail.
	Message  string
	Severity string
	Source   string
	Repo     string
	Ticket   string
	Actor    string
	Labels   []string
}

// The vocabulary is open, but the token shape is fixed so filters stay exact.
func normalizeFindingKind(kind string) (string, error) {
	kind = strings.ToLower(strings.TrimSpace(kind))
	if kind == "" {
		return "", fmt.Errorf("finding kind is required, e.g. %s", strings.Join(KnownFindingKinds, ", "))
	}
	for _, r := range kind {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9':
		case r == '-' || r == '_':
		default:
			return "", fmt.Errorf("invalid finding kind %q: lowercase letters, digits, - and _ only", kind)
		}
	}
	return kind, nil
}

// Entering the same observation twice refreshes one row, never duplicates it.
func manualFingerprint(kind, repo, ticket, message string) string {
	h := sha256.Sum256([]byte(kind + "\x00" + repo + "\x00" + ticket + "\x00" + message))
	return fmt.Sprintf("manual:%s:%x", kind, h[:8])
}

func splitFindingMessage(msg string) (title, detail string) {
	title, detail, found := strings.Cut(msg, "\n")
	if !found {
		return strings.TrimSpace(title), ""
	}
	return strings.TrimSpace(title), strings.TrimSpace(detail)
}

// A repeat on the same fingerprint advances the breach count; a resolved
// finding reopens, while promoted and wont_fix stand.
func (s *Store) AddFinding(ctx context.Context, m ManualFinding) (Finding, error) {
	kind, err := normalizeFindingKind(m.Kind)
	if err != nil {
		return Finding{}, err
	}
	if kind == FindingKindCheck {
		return Finding{}, errors.New("finding kind check is reserved for check reports; use finding record")
	}
	msg := strings.TrimSpace(m.Message)
	if msg == "" {
		return Finding{}, errors.New("finding message is required")
	}
	sev, err := validateSeverity(m.Severity)
	if err != nil {
		return Finding{}, err
	}
	source := strings.TrimSpace(m.Source)
	if source == "" {
		source = FindingSourceManual
	}
	if strings.HasPrefix(source, harnessPrefix) {
		return Finding{}, fmt.Errorf("the %q source prefix is reserved for the ledger's verdict on a check itself", harnessPrefix)
	}
	repo := strings.TrimSpace(m.Repo)
	ticket := ""
	if strings.TrimSpace(m.Ticket) != "" {
		id, err := ParseTicketKey(m.Ticket)
		if err != nil {
			return Finding{}, err
		}
		if _, err := s.GetTicket(ctx, id); err != nil {
			return Finding{}, err
		}
		ticket = TicketKey(id)
	}
	labels := make([]string, 0, len(m.Labels))
	for _, l := range m.Labels {
		if l = strings.TrimSpace(strings.ToLower(l)); l != "" {
			labels = append(labels, l)
		}
	}
	title, detail := splitFindingMessage(msg)
	fp := manualFingerprint(kind, repo, ticket, msg)
	ts := now()

	tx, err := s.beginWrite(ctx)
	if err != nil {
		return Finding{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var id int64
	var status, existingKind string
	err = tx.QueryRowContext(ctx, `SELECT id, status, kind FROM findings WHERE fingerprint = ?`, fp).Scan(&id, &status, &existingKind)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		res, err := tx.ExecContext(ctx,
			`INSERT INTO findings (fingerprint, source, kind, severity, title, detail, status, repo, actor, linked_ticket, streak, breaches, first_seen, last_seen)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, 1, ?, ?)`,
			fp, source, kind, sev, title, detail, FindingOpen, repo, strings.TrimSpace(m.Actor), ticket, ts, ts)
		if err != nil {
			return Finding{}, fmt.Errorf("add finding: %w", err)
		}
		if id, err = res.LastInsertId(); err != nil {
			return Finding{}, err
		}
	case err != nil:
		return Finding{}, err
	case existingKind != kind:
		return Finding{}, fmt.Errorf("finding fingerprint %q belongs to kind %q", fp, existingKind)
	default:
		newStatus := status
		if status == FindingResolved {
			newStatus = FindingOpen
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE findings SET status = ?, severity = ?, breaches = breaches + 1, last_seen = ? WHERE id = ?`,
			newStatus, sev, ts, id); err != nil {
			return Finding{}, err
		}
	}
	for _, l := range labels {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO finding_labels (finding_id, label, added_at) VALUES (?, ?, ?)`, id, l, ts); err != nil {
			return Finding{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Finding{}, err
	}
	return s.GetFinding(ctx, id)
}
