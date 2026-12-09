package work

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	StageOutcomeSuccess       = "success"
	StageOutcomeFailed        = "failed"
	StageOutcomeWaived        = "waived"
	StageOutcomeNotApplicable = "not_applicable"
	StageDeliveryDecision     = "delivery-decision"
)

var StageOutcomes = []string{StageOutcomeSuccess, StageOutcomeFailed, StageOutcomeWaived, StageOutcomeNotApplicable}

// ErrDeliveryDispositions reports a move to done refused because a required
// delivery stage still carries no disposition.
var ErrDeliveryDispositions = errors.New("missing required delivery stage dispositions")

// DeliveryProfileDefinition is an immutable repository-owned delivery contract.
// PolicyRef.Ref is opaque: bitwing stores and injects the pointer, never
// reading the document it names.
type DeliveryProfileDefinition struct {
	Key       string                    `json:"key"`
	Version   int                       `json:"version"`
	Title     string                    `json:"title,omitempty"`
	Selector  DeliveryProfileSelector   `json:"selector"`
	Priority  int                       `json:"priority,omitempty"`
	Stages    []DeliveryStageDefinition `json:"stages"`
	CreatedAt time.Time                 `json:"created_at,omitempty"`
}

type DeliveryProfileSelector struct {
	Repository string   `json:"repository"`
	Labels     []string `json:"labels,omitempty"`
}

type DeliveryStageDefinition struct {
	Key           string            `json:"key"`
	Title         string            `json:"title,omitempty"`
	Required      bool              `json:"required,omitempty"`
	ActorProfile  string            `json:"actor_profile,omitempty"`
	Prompt        string            `json:"prompt,omitempty"`
	PolicyRefs    []PolicyReference `json:"policy_refs,omitempty"`
	EvidenceKinds []string          `json:"evidence_kinds,omitempty"`
}

type PolicyReference struct {
	Ref        string `json:"ref"`
	Visibility string `json:"visibility,omitempty"`
}

type DeliveryProfilePin struct {
	Ticket     string                    `json:"ticket"`
	Repository string                    `json:"repository"`
	ProfileKey string                    `json:"profile_key"`
	Version    int                       `json:"profile_version"`
	Definition DeliveryProfileDefinition `json:"definition"`
	PinnedAt   time.Time                 `json:"pinned_at"`
}

// DeliveryProfileOptOut supersedes an earlier pin without deleting that
// immutable fact, and may be recorded before or after activation.
type DeliveryProfileOptOut struct {
	Ticket     string    `json:"ticket"`
	Repository string    `json:"repository"`
	Reason     string    `json:"reason"`
	Actor      string    `json:"actor,omitempty"`
	DecidedAt  time.Time `json:"decided_at"`
}

type DeliveryStageRun struct {
	ID          int64              `json:"id"`
	Ticket      string             `json:"ticket"`
	Repository  string             `json:"repository"`
	StageKey    string             `json:"stage"`
	Attempt     int                `json:"attempt"`
	Holder      string             `json:"holder"`
	StartedAt   time.Time          `json:"started_at"`
	CompletedAt *time.Time         `json:"completed_at,omitempty"`
	Outcome     string             `json:"outcome,omitempty"`
	Reason      string             `json:"reason,omitempty"`
	EvidenceIDs []int64            `json:"evidence_ids,omitempty"`
	Evidence    []WorkflowEvidence `json:"evidence,omitempty"`
	Revision    string             `json:"revision,omitempty"`
	ReleaseID   string             `json:"release_id,omitempty"`
	DurationMS  int64              `json:"duration_ms"`
}

type DeliveryObligation struct {
	Repository  string                  `json:"repository"`
	ProfileKey  string                  `json:"profile_key"`
	Version     int                     `json:"profile_version"`
	Stage       DeliveryStageDefinition `json:"stage"`
	Satisfied   bool                    `json:"satisfied"`
	Disposition string                  `json:"disposition,omitempty"`
	RunID       int64                   `json:"run_id,omitempty"`
}

type DeliveryDuration struct {
	Key        string `json:"key"`
	DurationMS int64  `json:"duration_ms"`
}

type TicketDeliveryContract struct {
	Ticket         string                  `json:"ticket"`
	Pins           []DeliveryProfilePin    `json:"pins"`
	OptOuts        []DeliveryProfileOptOut `json:"opt_outs"`
	Obligations    []DeliveryObligation    `json:"obligations"`
	Runs           []DeliveryStageRun      `json:"runs"`
	Missing        []string                `json:"missing,omitempty"`
	StageDurations []DeliveryDuration      `json:"stage_durations"`
	ActorDurations []DeliveryDuration      `json:"actor_durations"`
}

var ErrNoMatchingDeliveryProfile = errors.New("no matching delivery profile")

func validateDeliveryProfile(def DeliveryProfileDefinition) error {
	def.Key = strings.TrimSpace(def.Key)
	if def.Key == "" {
		return errors.New("delivery profile key is required")
	}
	if def.Version < 0 {
		return errors.New("delivery profile version cannot be negative")
	}
	if strings.TrimSpace(def.Selector.Repository) == "" {
		return errors.New("delivery profile selector.repository is required")
	}
	if len(def.Stages) == 0 {
		return errors.New("delivery profile must define at least one stage")
	}
	seen := map[string]bool{}
	for _, stage := range def.Stages {
		if strings.TrimSpace(stage.Key) == "" {
			return errors.New("delivery profile stage key is required")
		}
		if seen[stage.Key] {
			return fmt.Errorf("delivery profile repeats stage %q", stage.Key)
		}
		seen[stage.Key] = true
		for _, ref := range stage.PolicyRefs {
			if strings.TrimSpace(ref.Ref) == "" {
				return fmt.Errorf("delivery profile stage %q has an empty policy reference", stage.Key)
			}
			if ref.Visibility != "" && ref.Visibility != "public" && ref.Visibility != "private" {
				return fmt.Errorf("delivery profile stage %q policy %q has invalid visibility %q", stage.Key, ref.Ref, ref.Visibility)
			}
		}
		for _, kind := range stage.EvidenceKinds {
			if strings.TrimSpace(kind) == "" {
				return fmt.Errorf("delivery profile stage %q has an empty evidence kind", stage.Key)
			}
		}
	}
	return nil
}

// Query-only stores deliberately never migrate. A binary upgrade can therefore
// read a pre-delivery-schema database before the next writer opens it.
func missingDeliveryTable(err error, table string) bool {
	return err != nil && strings.Contains(err.Error(), "no such table: "+table)
}

// PutDeliveryProfile appends one immutable profile version. Version zero
// allocates the next version for the key.
func (s *Store) PutDeliveryProfile(ctx context.Context, def DeliveryProfileDefinition) (DeliveryProfileDefinition, error) {
	def.Key = strings.TrimSpace(def.Key)
	def.Selector.Repository = strings.TrimSpace(def.Selector.Repository)
	for i := range def.Stages {
		def.Stages[i].Key = strings.TrimSpace(def.Stages[i].Key)
	}
	if err := validateDeliveryProfile(def); err != nil {
		return DeliveryProfileDefinition{}, err
	}
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return DeliveryProfileDefinition{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if def.Version == 0 {
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) + 1 FROM delivery_profile_versions WHERE profile_key = ?`, def.Key).Scan(&def.Version); err != nil {
			return DeliveryProfileDefinition{}, err
		}
	}
	def.CreatedAt = time.Now().UTC()
	raw, err := json.Marshal(def)
	if err != nil {
		return DeliveryProfileDefinition{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO delivery_profile_versions (profile_key, version, definition_json, created_at) VALUES (?, ?, ?, ?)`, def.Key, def.Version, raw, def.CreatedAt.Format(time.RFC3339)); err != nil {
		return DeliveryProfileDefinition{}, fmt.Errorf("publish delivery profile %s@%d: %w", def.Key, def.Version, err)
	}
	if err := tx.Commit(); err != nil {
		return DeliveryProfileDefinition{}, err
	}
	return def, nil
}

func (s *Store) GetDeliveryProfile(ctx context.Context, key string, version int) (DeliveryProfileDefinition, error) {
	q := `SELECT definition_json, created_at FROM delivery_profile_versions WHERE profile_key = ?`
	args := []any{strings.TrimSpace(key)}
	if version > 0 {
		q += ` AND version = ?`
		args = append(args, version)
	} else {
		q += ` ORDER BY version DESC LIMIT 1`
	}
	var raw, created string
	if err := s.db.QueryRowContext(ctx, q, args...).Scan(&raw, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) || missingDeliveryTable(err, "delivery_profile_versions") {
			return DeliveryProfileDefinition{}, fmt.Errorf("delivery profile %s not found", key)
		}
		return DeliveryProfileDefinition{}, err
	}
	var def DeliveryProfileDefinition
	if err := json.Unmarshal([]byte(raw), &def); err != nil {
		return DeliveryProfileDefinition{}, fmt.Errorf("decode delivery profile %s: %w", key, err)
	}
	def.CreatedAt = parseTime(created)
	return def, nil
}

func (s *Store) ListDeliveryProfiles(ctx context.Context) ([]DeliveryProfileDefinition, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT definition_json, created_at FROM delivery_profile_versions ORDER BY profile_key, version`)
	if err != nil {
		if missingDeliveryTable(err, "delivery_profile_versions") {
			return []DeliveryProfileDefinition{}, nil
		}
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []DeliveryProfileDefinition{}
	for rows.Next() {
		var raw, created string
		if err := rows.Scan(&raw, &created); err != nil {
			return nil, err
		}
		var def DeliveryProfileDefinition
		if err := json.Unmarshal([]byte(raw), &def); err != nil {
			return nil, err
		}
		def.CreatedAt = parseTime(created)
		out = append(out, def)
	}
	return out, rows.Err()
}

func profileMatches(def DeliveryProfileDefinition, repo string, labels []string) bool {
	if def.Selector.Repository != repo && def.Selector.Repository != "*" {
		return false
	}
	for _, label := range def.Selector.Labels {
		if !slices.Contains(labels, label) {
			return false
		}
	}
	return true
}

func latestMatchingDeliveryProfileWith(ctx context.Context, q deliveryQueryer, repo string, labels []string) (DeliveryProfileDefinition, error) {
	rows, err := q.QueryContext(ctx, `SELECT definition_json, created_at FROM delivery_profile_versions ORDER BY profile_key, version`)
	if err != nil {
		return DeliveryProfileDefinition{}, err
	}
	defer func() { _ = rows.Close() }()
	all := []DeliveryProfileDefinition{}
	for rows.Next() {
		var def DeliveryProfileDefinition
		var raw, created string
		if err := rows.Scan(&raw, &created); err != nil {
			return DeliveryProfileDefinition{}, err
		}
		if err := json.Unmarshal([]byte(raw), &def); err != nil {
			return DeliveryProfileDefinition{}, err
		}
		def.CreatedAt = parseTime(created)
		all = append(all, def)
	}
	if err := rows.Err(); err != nil {
		return DeliveryProfileDefinition{}, err
	}
	latest := map[string]DeliveryProfileDefinition{}
	for _, def := range all {
		if profileMatches(def, repo, labels) && def.Version > latest[def.Key].Version {
			latest[def.Key] = def
		}
	}
	candidates := make([]DeliveryProfileDefinition, 0, len(latest))
	for _, def := range latest {
		candidates = append(candidates, def)
	}
	if len(candidates) == 0 {
		return DeliveryProfileDefinition{}, fmt.Errorf("%w for repository %s and labels %v", ErrNoMatchingDeliveryProfile, repo, labels)
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Priority != candidates[j].Priority {
			return candidates[i].Priority > candidates[j].Priority
		}
		if candidates[i].Selector.Repository != candidates[j].Selector.Repository {
			return candidates[i].Selector.Repository == repo
		}
		if len(candidates[i].Selector.Labels) != len(candidates[j].Selector.Labels) {
			return len(candidates[i].Selector.Labels) > len(candidates[j].Selector.Labels)
		}
		return candidates[i].Key < candidates[j].Key
	})
	if len(candidates) > 1 && candidates[0].Priority == candidates[1].Priority &&
		candidates[0].Selector.Repository == candidates[1].Selector.Repository &&
		len(candidates[0].Selector.Labels) == len(candidates[1].Selector.Labels) {
		return DeliveryProfileDefinition{}, fmt.Errorf("delivery profile match for %s is ambiguous between %s and %s; change selector labels or priority", repo, candidates[0].Key, candidates[1].Key)
	}
	return candidates[0], nil
}

// PinDeliveryProfile resolves the current match once and snapshots it for one
// ticket/repository pair. Repeating it returns the original pin, so an in-flight
// ticket never changes when a profile's next version is published. As the
// repair/opt-in path it also clears an explicit opt-out.
func (s *Store) PinDeliveryProfile(ctx context.Context, ticketID int64, repo string) (DeliveryProfilePin, error) {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return DeliveryProfilePin{}, errors.New("repository is required")
	}
	conn, err := s.beginWriteConn(ctx)
	if err != nil {
		return DeliveryProfilePin{}, err
	}
	defer func() { _ = conn.Close() }()
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
		}
	}()
	ticket, err := deliveryTicketSnapshotWith(ctx, conn, ticketID)
	if err != nil {
		return DeliveryProfilePin{}, err
	}
	if _, err := conn.ExecContext(ctx, `DELETE FROM ticket_delivery_profile_opt_outs WHERE ticket_id = ? AND repo = ?`, ticketID, repo); err != nil && !missingDeliveryTable(err, "ticket_delivery_profile_opt_outs") {
		return DeliveryProfilePin{}, err
	}
	pin, err := pinDeliveryProfileWith(ctx, conn, ticket, repo)
	if err != nil {
		return DeliveryProfilePin{}, err
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return DeliveryProfilePin{}, err
	}
	committed = true
	if err := conn.Close(); err != nil {
		return DeliveryProfilePin{}, err
	}
	return pin, nil
}

type deliveryWriter interface {
	deliveryQueryer
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// Mutation paths call this only after BEGIN IMMEDIATE, so a repository or label
// write either lands before the snapshot or waits for the mutation to commit.
func deliveryTicketSnapshotWith(ctx context.Context, q deliveryQueryer, ticketID int64) (Ticket, error) {
	ticket := Ticket{ID: ticketID, Key: TicketKey(ticketID)}
	if err := q.QueryRowContext(ctx, `SELECT status, repo FROM tickets WHERE id = ?`, ticketID).Scan(&ticket.Status, &ticket.Repo); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Ticket{}, fmt.Errorf("ticket %s %w", ticket.Key, ErrTicketNotFound)
		}
		return Ticket{}, err
	}
	rows, err := q.QueryContext(ctx, `SELECT label FROM ticket_labels WHERE ticket_id = ? ORDER BY label`, ticketID)
	if err != nil {
		return Ticket{}, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var label string
		if err := rows.Scan(&label); err != nil {
			return Ticket{}, err
		}
		ticket.Labels = append(ticket.Labels, label)
	}
	if err := rows.Err(); err != nil {
		return Ticket{}, err
	}
	return ticket, nil
}

func pinDeliveryProfileWith(ctx context.Context, w deliveryWriter, ticket Ticket, repo string) (DeliveryProfilePin, error) {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return DeliveryProfilePin{}, errors.New("repository is required")
	}
	if pin, ok, err := deliveryProfilePinWith(ctx, w, ticket.ID, repo); err != nil {
		return DeliveryProfilePin{}, err
	} else if ok {
		return pin, nil
	}
	def, err := latestMatchingDeliveryProfileWith(ctx, w, repo, ticket.Labels)
	if err != nil {
		return DeliveryProfilePin{}, err
	}
	raw, err := json.Marshal(def)
	if err != nil {
		return DeliveryProfilePin{}, err
	}
	ts := now()
	if _, err := w.ExecContext(ctx, `INSERT INTO ticket_delivery_profile_pins (ticket_id, repo, profile_key, profile_version, definition_json, pinned_at) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(ticket_id, repo) DO NOTHING`, ticket.ID, repo, def.Key, def.Version, raw, ts); err != nil {
		return DeliveryProfilePin{}, err
	}
	pin, _, err := deliveryProfilePinWith(ctx, w, ticket.ID, repo)
	return pin, err
}

// OptOutDeliveryProfile records a durable reason not to activate a matching
// repository profile. Any pin stays stored as history but is omitted from the
// active contract and the completion door.
func (s *Store) OptOutDeliveryProfile(ctx context.Context, ticketID int64, repo, reason, actor string) (DeliveryProfileOptOut, error) {
	repo, reason, actor = strings.TrimSpace(repo), strings.TrimSpace(reason), strings.TrimSpace(actor)
	if repo == "" {
		return DeliveryProfileOptOut{}, errors.New("repository is required")
	}
	if reason == "" {
		return DeliveryProfileOptOut{}, errors.New("delivery profile opt-out requires a reason")
	}
	if _, err := s.GetTicket(ctx, ticketID); err != nil {
		return DeliveryProfileOptOut{}, err
	}
	ts := now()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO ticket_delivery_profile_opt_outs (ticket_id, repo, reason, actor, decided_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(ticket_id, repo) DO UPDATE SET reason = excluded.reason, actor = excluded.actor, decided_at = excluded.decided_at`,
		ticketID, repo, reason, actor, ts); err != nil {
		return DeliveryProfileOptOut{}, err
	}
	return DeliveryProfileOptOut{Ticket: TicketKey(ticketID), Repository: repo, Reason: reason, Actor: actor, DecidedAt: parseTime(ts)}, nil
}

func (s *Store) ListDeliveryProfileOptOuts(ctx context.Context, ticketID int64) ([]DeliveryProfileOptOut, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT repo, reason, actor, decided_at FROM ticket_delivery_profile_opt_outs WHERE ticket_id = ? ORDER BY repo`, ticketID)
	if err != nil {
		if missingDeliveryTable(err, "ticket_delivery_profile_opt_outs") {
			return []DeliveryProfileOptOut{}, nil
		}
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []DeliveryProfileOptOut{}
	for rows.Next() {
		var decision DeliveryProfileOptOut
		var decided string
		if err := rows.Scan(&decision.Repository, &decision.Reason, &decision.Actor, &decided); err != nil {
			return nil, err
		}
		decision.Ticket, decision.DecidedAt = TicketKey(ticketID), parseTime(decided)
		out = append(out, decision)
	}
	return out, rows.Err()
}

// ActivateDeliveryContracts snapshots the matching profile for every repository
// associated with a ticket. A missing profile is a valid no-contract result;
// ambiguity and storage failures remain errors.
func (s *Store) ActivateDeliveryContracts(ctx context.Context, ticketID int64) ([]DeliveryProfilePin, error) {
	conn, err := s.beginWriteConn(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
		}
	}()
	ticket, err := deliveryTicketSnapshotWith(ctx, conn, ticketID)
	if err != nil {
		return nil, err
	}
	pins, err := activateDeliveryContractsWith(ctx, conn, ticket)
	if err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return nil, err
	}
	committed = true
	if err := conn.Close(); err != nil {
		return nil, err
	}
	return pins, nil
}

func activateDeliveryContractsWith(ctx context.Context, w deliveryWriter, ticket Ticket) ([]DeliveryProfilePin, error) {
	repos := []string{}
	if repo := strings.TrimSpace(ticket.Repo); repo != "" {
		repos = append(repos, repo)
	}
	rows, err := w.QueryContext(ctx, deliverySelect+` WHERE ticket_id = ? ORDER BY id ASC`, ticket.ID)
	if err != nil {
		return nil, err
	}
	deliveries, err := scanDeliveries(rows)
	closeErr := rows.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	for _, delivery := range deliveries {
		if delivery.Status != DeliveryWithdrawn && !slices.Contains(repos, delivery.Repo) {
			repos = append(repos, delivery.Repo)
		}
	}
	pins := []DeliveryProfilePin{}
	for _, repo := range repos {
		pin, activated, err := activateDeliveryContractWith(ctx, w, ticket, repo)
		if err != nil {
			return nil, err
		}
		if activated {
			pins = append(pins, pin)
		}
	}
	return pins, nil
}

func activateDeliveryContractWith(ctx context.Context, w deliveryWriter, ticket Ticket, repo string) (DeliveryProfilePin, bool, error) {
	var optedOut int
	err := w.QueryRowContext(ctx, `SELECT COUNT(*) FROM ticket_delivery_profile_opt_outs WHERE ticket_id = ? AND repo = ?`, ticket.ID, repo).Scan(&optedOut)
	if missingDeliveryTable(err, "ticket_delivery_profile_opt_outs") {
		err = nil
	}
	if err != nil || optedOut > 0 {
		return DeliveryProfilePin{}, false, err
	}
	pin, err := pinDeliveryProfileWith(ctx, w, ticket, repo)
	if errors.Is(err, ErrNoMatchingDeliveryProfile) {
		return DeliveryProfilePin{}, false, nil
	}
	return pin, err == nil, err
}

func (s *Store) deliveryProfilePin(ctx context.Context, ticketID int64, repo string) (DeliveryProfilePin, bool, error) {
	return deliveryProfilePinWith(ctx, s.db, ticketID, repo)
}

func deliveryProfilePinWith(ctx context.Context, q deliveryQueryer, ticketID int64, repo string) (DeliveryProfilePin, bool, error) {
	var pin DeliveryProfilePin
	var raw, pinned string
	err := q.QueryRowContext(ctx, `SELECT profile_key, profile_version, definition_json, pinned_at FROM ticket_delivery_profile_pins WHERE ticket_id = ? AND repo = ?`, ticketID, repo).Scan(&pin.ProfileKey, &pin.Version, &raw, &pinned)
	if errors.Is(err, sql.ErrNoRows) || missingDeliveryTable(err, "ticket_delivery_profile_pins") {
		return DeliveryProfilePin{}, false, nil
	}
	if err != nil {
		return DeliveryProfilePin{}, false, err
	}
	if err := json.Unmarshal([]byte(raw), &pin.Definition); err != nil {
		return DeliveryProfilePin{}, false, err
	}
	pin.Ticket, pin.Repository, pin.PinnedAt = TicketKey(ticketID), repo, parseTime(pinned)
	return pin, true, nil
}

func (s *Store) ListDeliveryProfilePins(ctx context.Context, ticketID int64) ([]DeliveryProfilePin, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT repo, profile_key, profile_version, definition_json, pinned_at FROM ticket_delivery_profile_pins WHERE ticket_id = ? ORDER BY repo`, ticketID)
	if err != nil {
		if missingDeliveryTable(err, "ticket_delivery_profile_pins") {
			return []DeliveryProfilePin{}, nil
		}
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []DeliveryProfilePin{}
	for rows.Next() {
		var pin DeliveryProfilePin
		var raw, pinned string
		if err := rows.Scan(&pin.Repository, &pin.ProfileKey, &pin.Version, &raw, &pinned); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &pin.Definition); err != nil {
			return nil, err
		}
		pin.Ticket, pin.PinnedAt = TicketKey(ticketID), parseTime(pinned)
		out = append(out, pin)
	}
	return out, rows.Err()
}

// ensureDeliveryContracts snapshots the matching repository profiles for a
// ticket that has none, so evidence and stage attempts do not depend on the
// in_flight transition that normally pins them having already run.
func (s *Store) ensureDeliveryContracts(ctx context.Context, ticketID int64) error {
	pins, err := s.ListDeliveryProfilePins(ctx, ticketID)
	if err != nil || len(pins) > 0 {
		return err
	}
	_, err = s.ActivateDeliveryContracts(ctx, ticketID)
	return err
}

func (s *Store) pinnedStage(ctx context.Context, ticketID int64, repo, stageKey string) (DeliveryStageDefinition, error) {
	pin, ok, err := s.deliveryProfilePin(ctx, ticketID, repo)
	if err != nil {
		return DeliveryStageDefinition{}, err
	}
	if !ok {
		return DeliveryStageDefinition{}, fmt.Errorf("%s has no delivery profile pinned for %s", TicketKey(ticketID), repo)
	}
	for _, stage := range pin.Definition.Stages {
		if stage.Key == stageKey {
			return stage, nil
		}
	}
	return DeliveryStageDefinition{}, fmt.Errorf("delivery profile %s@%d has no stage %q", pin.ProfileKey, pin.Version, stageKey)
}

func (s *Store) StartDeliveryStage(ctx context.Context, ticketID int64, repo, stageKey, holder, revision, releaseID string) (DeliveryStageRun, error) {
	repo, stageKey, holder = strings.TrimSpace(repo), strings.TrimSpace(stageKey), strings.TrimSpace(holder)
	if holder == "" {
		return DeliveryStageRun{}, errors.New("opaque holder is required")
	}
	if err := s.ensureDeliveryContracts(ctx, ticketID); err != nil {
		return DeliveryStageRun{}, err
	}
	if _, err := s.pinnedStage(ctx, ticketID, repo, stageKey); err != nil {
		return DeliveryStageRun{}, err
	}
	conn, err := s.beginWriteConn(ctx)
	if err != nil {
		return DeliveryStageRun{}, err
	}
	defer func() { _ = conn.Close() }()
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
		}
	}()
	var attempt int
	if err := conn.QueryRowContext(ctx, `SELECT COALESCE(MAX(attempt), 0) + 1 FROM delivery_stage_runs WHERE ticket_id = ? AND repo = ? AND stage_key = ?`, ticketID, repo, stageKey).Scan(&attempt); err != nil {
		return DeliveryStageRun{}, err
	}
	ts := now()
	res, err := conn.ExecContext(ctx, `INSERT INTO delivery_stage_runs (ticket_id, repo, stage_key, attempt, holder, started_at, revision, release_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, ticketID, repo, stageKey, attempt, holder, ts, strings.TrimSpace(revision), strings.TrimSpace(releaseID))
	if err != nil {
		return DeliveryStageRun{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return DeliveryStageRun{}, err
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return DeliveryStageRun{}, err
	}
	committed = true
	if err := conn.Close(); err != nil {
		return DeliveryStageRun{}, err
	}
	return s.DeliveryStageRun(ctx, ticketID, id)
}

func (s *Store) CompleteDeliveryStage(ctx context.Context, ticketID, runID int64, holder, outcome, reason string, evidenceIDs []int64, revision, releaseID string) (DeliveryStageRun, error) {
	holder, outcome, reason = strings.TrimSpace(holder), strings.TrimSpace(outcome), strings.TrimSpace(reason)
	if !slices.Contains(StageOutcomes, outcome) {
		return DeliveryStageRun{}, fmt.Errorf("invalid stage outcome %q: valid: %v", outcome, StageOutcomes)
	}
	run, err := s.DeliveryStageRun(ctx, ticketID, runID)
	if err != nil {
		return DeliveryStageRun{}, err
	}
	if run.CompletedAt != nil {
		if run.Holder == holder && run.Outcome == outcome {
			return run, nil
		}
		return DeliveryStageRun{}, fmt.Errorf("delivery stage run %d is already complete", runID)
	}
	if holder == "" || holder != run.Holder {
		return DeliveryStageRun{}, fmt.Errorf("delivery stage run %d is held by %q, not %q", runID, run.Holder, holder)
	}
	if outcome != StageOutcomeSuccess && reason == "" {
		return DeliveryStageRun{}, fmt.Errorf("stage outcome %s requires a reason", outcome)
	}
	stage, err := s.pinnedStage(ctx, ticketID, run.Repository, run.StageKey)
	if err != nil {
		return DeliveryStageRun{}, err
	}
	if outcome == StageOutcomeSuccess {
		kinds, err := s.workflowEvidenceKinds(ctx, ticketID, evidenceIDs)
		if err != nil {
			return DeliveryStageRun{}, err
		}
		for _, required := range stage.EvidenceKinds {
			if !slices.Contains(kinds, required) {
				return DeliveryStageRun{}, fmt.Errorf("stage %s success requires workflow evidence kind %q", stage.Key, required)
			}
		}
	}
	raw, _ := json.Marshal(evidenceIDs)
	completed := now()
	res, err := s.db.ExecContext(ctx, `UPDATE delivery_stage_runs SET completed_at = ?, outcome = ?, reason = ?, evidence_ids_json = ?, revision = CASE WHEN ? = '' THEN revision ELSE ? END, release_id = CASE WHEN ? = '' THEN release_id ELSE ? END WHERE id = ? AND ticket_id = ? AND completed_at IS NULL`, completed, outcome, reason, raw, strings.TrimSpace(revision), strings.TrimSpace(revision), strings.TrimSpace(releaseID), strings.TrimSpace(releaseID), runID, ticketID)
	if err != nil {
		return DeliveryStageRun{}, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return DeliveryStageRun{}, fmt.Errorf("delivery stage run %d changed while completing; retry", runID)
	}
	return s.DeliveryStageRun(ctx, ticketID, runID)
}

func (s *Store) workflowEvidenceKinds(ctx context.Context, ticketID int64, ids []int64) ([]string, error) {
	kinds := []string{}
	for _, id := range ids {
		var kind string
		if err := s.db.QueryRowContext(ctx, `SELECT kind FROM ticket_workflow_evidence WHERE id = ? AND ticket_id = ?`, id, ticketID).Scan(&kind); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, fmt.Errorf("workflow evidence %d does not belong to %s", id, TicketKey(ticketID))
			}
			return nil, err
		}
		kinds = append(kinds, kind)
	}
	return kinds, nil
}

const deliveryStageRunSelect = `SELECT id, ticket_id, repo, stage_key, attempt, holder, started_at, COALESCE(completed_at, ''), outcome, reason, evidence_ids_json, revision, release_id FROM delivery_stage_runs`

func (s *Store) DeliveryStageRun(ctx context.Context, ticketID, runID int64) (DeliveryStageRun, error) {
	run, ticket, err := scanDeliveryStageRunRaw(s.db.QueryRowContext(ctx, deliveryStageRunSelect+` WHERE id = ? AND ticket_id = ?`, runID, ticketID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) || missingDeliveryTable(err, "delivery_stage_runs") {
			return DeliveryStageRun{}, fmt.Errorf("delivery stage run %d not found", runID)
		}
		return DeliveryStageRun{}, err
	}
	return s.hydrateDeliveryStageEvidence(ctx, ticket, run)
}

func (s *Store) ListDeliveryStageRuns(ctx context.Context, ticketID int64) ([]DeliveryStageRun, error) {
	rows, err := s.db.QueryContext(ctx, deliveryStageRunSelect+` WHERE ticket_id = ? ORDER BY id`, ticketID)
	if err != nil {
		if missingDeliveryTable(err, "delivery_stage_runs") {
			return []DeliveryStageRun{}, nil
		}
		return nil, err
	}
	out := []DeliveryStageRun{}
	for rows.Next() {
		run, _, err := scanDeliveryStageRunRaw(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, run)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i], err = s.hydrateDeliveryStageEvidence(ctx, ticketID, out[i])
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func scanDeliveryStageRunRaw(row rowScanner) (DeliveryStageRun, int64, error) {
	var run DeliveryStageRun
	var ticketID int64
	var started, completed, raw string
	if err := row.Scan(&run.ID, &ticketID, &run.Repository, &run.StageKey, &run.Attempt, &run.Holder, &started, &completed, &run.Outcome, &run.Reason, &raw, &run.Revision, &run.ReleaseID); err != nil {
		return DeliveryStageRun{}, 0, err
	}
	run.Ticket, run.StartedAt = TicketKey(ticketID), parseTime(started)
	if completed != "" {
		t := parseTime(completed)
		run.CompletedAt = &t
		run.DurationMS = t.Sub(run.StartedAt).Milliseconds()
	} else {
		run.DurationMS = time.Since(run.StartedAt).Milliseconds()
	}
	if err := json.Unmarshal([]byte(raw), &run.EvidenceIDs); err != nil {
		return DeliveryStageRun{}, 0, err
	}
	return run, ticketID, nil
}

func (s *Store) hydrateDeliveryStageEvidence(ctx context.Context, ticketID int64, run DeliveryStageRun) (DeliveryStageRun, error) {
	for _, id := range run.EvidenceIDs {
		var evidence WorkflowEvidence
		var payload, created string
		if err := s.db.QueryRowContext(ctx, `SELECT kind, revision, payload_json, actor, created_at FROM ticket_workflow_evidence WHERE id = ? AND ticket_id = ?`, id, ticketID).Scan(&evidence.Kind, &evidence.Revision, &payload, &evidence.Actor, &created); err != nil {
			return DeliveryStageRun{}, err
		}
		evidence.ID, evidence.Ticket, evidence.Payload, evidence.CreatedAt = id, TicketKey(ticketID), json.RawMessage(payload), parseTime(created)
		run.Evidence = append(run.Evidence, evidence)
	}
	return run, nil
}

func dispositionSatisfies(outcome string) bool {
	return outcome == StageOutcomeSuccess || outcome == StageOutcomeWaived || outcome == StageOutcomeNotApplicable
}

func (s *Store) TicketDeliveryContract(ctx context.Context, ticketID int64) (TicketDeliveryContract, error) {
	if _, err := s.GetTicket(ctx, ticketID); err != nil {
		return TicketDeliveryContract{}, err
	}
	pins, err := s.ListDeliveryProfilePins(ctx, ticketID)
	if err != nil {
		return TicketDeliveryContract{}, err
	}
	runs, err := s.ListDeliveryStageRuns(ctx, ticketID)
	if err != nil {
		return TicketDeliveryContract{}, err
	}
	optOuts, err := s.ListDeliveryProfileOptOuts(ctx, ticketID)
	if err != nil {
		return TicketDeliveryContract{}, err
	}
	optedOut := map[string]bool{}
	for _, decision := range optOuts {
		optedOut[decision.Repository] = true
	}
	activePins := make([]DeliveryProfilePin, 0, len(pins))
	for _, pin := range pins {
		if !optedOut[pin.Repository] {
			activePins = append(activePins, pin)
		}
	}
	out := TicketDeliveryContract{Ticket: TicketKey(ticketID), Pins: pins, OptOuts: optOuts, Runs: runs, Obligations: []DeliveryObligation{}, StageDurations: []DeliveryDuration{}, ActorDurations: []DeliveryDuration{}}
	stageTotals, actorTotals := map[string]int64{}, map[string]int64{}
	for _, run := range runs {
		stageTotals[run.Repository+"/"+run.StageKey] += run.DurationMS
		actorTotals[run.Holder] += run.DurationMS
	}
	for _, pin := range activePins {
		for _, stage := range pin.Definition.Stages {
			ob := DeliveryObligation{Repository: pin.Repository, ProfileKey: pin.ProfileKey, Version: pin.Version, Stage: stage}
			for i := len(runs) - 1; i >= 0; i-- {
				if runs[i].Repository == pin.Repository && runs[i].StageKey == stage.Key && dispositionSatisfies(runs[i].Outcome) {
					ob.Satisfied, ob.Disposition, ob.RunID = true, runs[i].Outcome, runs[i].ID
					break
				}
			}
			if stage.Required && stage.Key == StageDeliveryDecision && !ob.Satisfied {
				out.Missing = append(out.Missing, pin.Repository+"/"+stage.Key)
			}
			out.Obligations = append(out.Obligations, ob)
		}
	}
	for key, duration := range stageTotals {
		out.StageDurations = append(out.StageDurations, DeliveryDuration{Key: key, DurationMS: duration})
	}
	for key, duration := range actorTotals {
		out.ActorDurations = append(out.ActorDurations, DeliveryDuration{Key: key, DurationMS: duration})
	}
	sort.Slice(out.StageDurations, func(i, j int) bool { return out.StageDurations[i].Key < out.StageDurations[j].Key })
	sort.Slice(out.ActorDurations, func(i, j int) bool { return out.ActorDurations[i].Key < out.ActorDurations[j].Key })
	return out, nil
}

type deliveryQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Keeping this read on the completion writer's connection makes a disposition
// and a terminal transition serialize instead of racing across the door.
func deliveryCompletionBlockersWith(ctx context.Context, q deliveryQueryer, ticketID int64) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT repo, definition_json FROM ticket_delivery_profile_pins WHERE ticket_id = ? ORDER BY repo`, ticketID)
	if err != nil {
		return nil, err
	}
	type pinned struct {
		repo string
		def  DeliveryProfileDefinition
	}
	pins := []pinned{}
	for rows.Next() {
		var p pinned
		var raw string
		if err := rows.Scan(&p.repo, &raw); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &p.def); err != nil {
			_ = rows.Close()
			return nil, err
		}
		pins = append(pins, p)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	missing := []string{}
	for _, pin := range pins {
		var optedOut int
		if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM ticket_delivery_profile_opt_outs WHERE ticket_id = ? AND repo = ?`, ticketID, pin.repo).Scan(&optedOut); err != nil {
			if !missingDeliveryTable(err, "ticket_delivery_profile_opt_outs") {
				return nil, err
			}
		}
		if optedOut > 0 {
			continue
		}
		for _, stage := range pin.def.Stages {
			if !stage.Required || stage.Key != StageDeliveryDecision {
				continue
			}
			var count int
			if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM delivery_stage_runs WHERE ticket_id = ? AND repo = ? AND stage_key = ? AND outcome IN (?, ?, ?)`, ticketID, pin.repo, stage.Key, StageOutcomeSuccess, StageOutcomeWaived, StageOutcomeNotApplicable).Scan(&count); err != nil {
				return nil, err
			}
			if count == 0 {
				missing = append(missing, pin.repo+"/"+stage.Key)
			}
		}
	}
	return missing, nil
}
