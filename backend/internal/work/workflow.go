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
	// DefaultWorkflowKey is the immutable workflow assigned to any ticket
	// that does not explicitly select another.
	DefaultWorkflowKey     = "ticket"
	DefaultWorkflowVersion = 1
	EventWorkflow          = "workflow"
)

// WorkflowDefinition is an immutable, versioned ticket state machine, stored as
// JSON. Runtime and provider policy belong to the coordinator and are absent here.
type WorkflowDefinition struct {
	Key          string               `json:"key"`
	Version      int                  `json:"version"`
	Title        string               `json:"title,omitempty"`
	InitialState string               `json:"initial_state"`
	States       []WorkflowState      `json:"states"`
	Transitions  []WorkflowTransition `json:"transitions"`
	CreatedAt    time.Time            `json:"created_at,omitempty"`
}

// WorkflowState describes a node and its presentation. Queue is empty outside
// the work line, "now" for active work, "next" for accepted upcoming work.
// Order lets consumers drain toward done without recognizing state names.
type WorkflowState struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	Order    int    `json:"order"`
	Terminal bool   `json:"terminal,omitempty"`
	Queue    string `json:"queue,omitempty"`
	Turn     string `json:"turn,omitempty"`
}

// WorkflowTransition is one named legal edge. Turn overrides the destination
// state's default turn. Bitwing never interprets a requirement's payload.
type WorkflowTransition struct {
	Name         string                        `json:"name"`
	From         []string                      `json:"from"`
	To           string                        `json:"to"`
	Turn         string                        `json:"turn,omitempty"`
	Requirements []WorkflowEvidenceRequirement `json:"requirements,omitempty"`
}

type WorkflowEvidenceRequirement struct {
	Kind          string `json:"kind"`
	RevisionBound bool   `json:"revision_bound,omitempty"`
}

type WorkflowEvidence struct {
	ID        int64           `json:"id"`
	Ticket    string          `json:"ticket"`
	Kind      string          `json:"kind"`
	Revision  string          `json:"revision,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	Actor     string          `json:"actor,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
}

// WorkflowTransitionOccurrence is the durable receipt for one custom workflow
// transition. IdempotencyKey is the caller-stable identity a replay matches on.
type WorkflowTransitionOccurrence struct {
	ID              int64     `json:"id"`
	Ticket          string    `json:"ticket"`
	WorkflowKey     string    `json:"workflow_key"`
	WorkflowVersion int       `json:"workflow_version"`
	TransitionName  string    `json:"transition_name"`
	FromState       string    `json:"from_state"`
	ToState         string    `json:"to_state"`
	Revision        string    `json:"revision,omitempty"`
	Actor           string    `json:"actor,omitempty"`
	IdempotencyKey  string    `json:"idempotency_key"`
	CreatedAt       time.Time `json:"created_at"`
}

type WorkflowTransitionResult struct {
	Ticket     Ticket                       `json:"ticket"`
	Occurrence WorkflowTransitionOccurrence `json:"occurrence"`
	Replayed   bool                         `json:"replayed"`
}

// TicketTransition is the transition discovery projection. MissingEvidence is
// empty exactly when Apply may succeed at Revision.
type TicketTransition struct {
	WorkflowTransition
	MissingEvidence []WorkflowEvidenceRequirement `json:"missing_evidence,omitempty"`
}

// UnmarshalJSON must decode explicitly: the embedded WorkflowTransition's
// UnmarshalJSON is promoted here, and default decoding would silently drop
// every field declared outside it.
func (t *TicketTransition) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, &t.WorkflowTransition); err != nil {
		return err
	}
	var outer struct {
		MissingEvidence []WorkflowEvidenceRequirement `json:"missing_evidence"`
	}
	if err := json.Unmarshal(data, &outer); err != nil {
		return err
	}
	t.MissingEvidence = outer.MissingEvidence
	return nil
}

func defaultWorkflow() WorkflowDefinition {
	return WorkflowDefinition{
		Key: DefaultWorkflowKey, Version: DefaultWorkflowVersion,
		Title: "Bitwing ticket lifecycle", InitialState: StatusTriage,
		States: []WorkflowState{
			{Name: StatusTriage, Label: "triage", Order: 10, Turn: TurnAgent},
			{Name: StatusReady, Label: "ready", Order: 20, Queue: "next", Turn: TurnAgent},
			{Name: StatusInFlight, Label: "in flight", Order: 30, Queue: "now", Turn: TurnAgent},
			{Name: StatusDone, Label: "done", Order: 50, Terminal: true},
			{Name: StatusCancelled, Label: "cancelled", Order: 60, Terminal: true},
		},
		Transitions: []WorkflowTransition{
			{Name: "park", From: []string{StatusReady, StatusInFlight}, To: StatusTriage, Turn: TurnAgent},
			{Name: "resume", From: []string{StatusTriage}, To: StatusReady, Turn: TurnAgent},
			{Name: "start", From: []string{StatusTriage, StatusReady, StatusInFlight}, To: StatusInFlight, Turn: TurnAgent},
			{Name: "complete", From: []string{StatusInFlight}, To: StatusDone},
			{Name: "cancel", From: []string{StatusTriage, StatusReady, StatusInFlight}, To: StatusCancelled},
		},
	}
}

// defaultWorkflowJSON encodes the built-in lifecycle for the mirror row
// in workflow_versions. Order 40 is left a gap: order is only ever compared, so
// renumbering done and cancelled would churn stored consumers for no gain.
func defaultWorkflowJSON() (WorkflowDefinition, string, error) {
	def := defaultWorkflow()
	def.CreatedAt = time.Now().UTC()
	raw, err := json.Marshal(def)
	if err != nil {
		return WorkflowDefinition{}, "", fmt.Errorf("encode default workflow: %w", err)
	}
	return def, string(raw), nil
}

func validateWorkflow(def WorkflowDefinition) error {
	def.Key = strings.TrimSpace(def.Key)
	if def.Key == "" {
		return errors.New("workflow key is required")
	}
	if def.Version < 0 {
		return errors.New("workflow version cannot be negative")
	}
	if len(def.States) == 0 {
		return errors.New("workflow must define at least one state")
	}
	states := make(map[string]WorkflowState, len(def.States))
	orders := make(map[int]string, len(def.States))
	for _, state := range def.States {
		if strings.TrimSpace(state.Name) == "" {
			return errors.New("workflow state name is required")
		}
		if _, exists := states[state.Name]; exists {
			return fmt.Errorf("duplicate workflow state %q", state.Name)
		}
		if other, exists := orders[state.Order]; exists {
			return fmt.Errorf("workflow states %q and %q share order %d", other, state.Name, state.Order)
		}
		if state.Queue != "" && state.Queue != "now" && state.Queue != "next" {
			return fmt.Errorf("workflow state %q has invalid queue %q: use now, next, or empty", state.Name, state.Queue)
		}
		if !slices.Contains(Turns, state.Turn) {
			return fmt.Errorf("workflow state %q has invalid turn %q: use agent, owner, or empty", state.Name, state.Turn)
		}
		if state.Terminal && (state.Queue != "" || state.Turn != "") {
			return fmt.Errorf("terminal workflow state %q cannot be queued or seat a turn", state.Name)
		}
		states[state.Name], orders[state.Order] = state, state.Name
	}
	if _, ok := states[def.InitialState]; !ok {
		return fmt.Errorf("initial state %q is not defined", def.InitialState)
	}
	seenTransitions := make(map[string]bool, len(def.Transitions))
	for _, transition := range def.Transitions {
		if strings.TrimSpace(transition.Name) == "" {
			return errors.New("workflow transition name is required")
		}
		if seenTransitions[transition.Name] {
			return fmt.Errorf("duplicate workflow transition %q", transition.Name)
		}
		seenTransitions[transition.Name] = true
		if _, ok := states[transition.To]; !ok {
			return fmt.Errorf("transition %q targets unknown state %q", transition.Name, transition.To)
		}
		if len(transition.From) == 0 {
			return fmt.Errorf("transition %q must name at least one source state", transition.Name)
		}
		for _, from := range transition.From {
			if _, ok := states[from]; !ok {
				return fmt.Errorf("transition %q starts at unknown state %q", transition.Name, from)
			}
		}
		if !slices.Contains(Turns, transition.Turn) {
			return fmt.Errorf("transition %q has invalid turn %q: use agent, owner, or empty", transition.Name, transition.Turn)
		}
		if states[transition.To].Terminal && transition.Turn != "" {
			return fmt.Errorf("transition %q cannot seat turn %q on terminal state %q", transition.Name, transition.Turn, transition.To)
		}
		seenRequirements := map[string]bool{}
		for _, req := range transition.Requirements {
			if strings.TrimSpace(req.Kind) == "" {
				return fmt.Errorf("transition %q has an empty evidence kind", transition.Name)
			}
			if seenRequirements[req.Kind] {
				return fmt.Errorf("transition %q repeats evidence kind %q", transition.Name, req.Kind)
			}
			seenRequirements[req.Kind] = true
		}
	}
	return nil
}

// PutWorkflow appends an immutable version; a zero Version allocates the next.
// Existing rows are never updated, so pinned tickets keep their semantics.
func (s *Store) PutWorkflow(ctx context.Context, def WorkflowDefinition) (WorkflowDefinition, error) {
	def.Key = strings.TrimSpace(def.Key)
	if def.Key == DefaultWorkflowKey {
		return WorkflowDefinition{}, fmt.Errorf("workflow key %q is reserved for Bitwing's default lifecycle", DefaultWorkflowKey)
	}
	if err := validateWorkflow(def); err != nil {
		return WorkflowDefinition{}, err
	}
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if def.Version == 0 {
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) + 1 FROM workflow_versions WHERE workflow_key = ?`, def.Key).Scan(&def.Version); err != nil {
			return WorkflowDefinition{}, err
		}
	}
	def.CreatedAt = time.Now().UTC()
	raw, err := json.Marshal(def)
	if err != nil {
		return WorkflowDefinition{}, err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO workflow_versions (workflow_key, version, definition_json, created_at) VALUES (?, ?, ?, ?)`,
		def.Key, def.Version, string(raw), def.CreatedAt.Format(time.RFC3339)); err != nil {
		return WorkflowDefinition{}, fmt.Errorf("publish workflow %s@%d: %w", def.Key, def.Version, err)
	}
	if err := tx.Commit(); err != nil {
		return WorkflowDefinition{}, err
	}
	s.cacheWorkflow(def)
	return def, nil
}

func usesDefaultWorkflow(ticket Ticket) bool {
	return ticket.UsesDefaultWorkflow()
}

func (s *Store) GetWorkflow(ctx context.Context, key string, version int) (WorkflowDefinition, error) {
	if version > 0 {
		if def, ok := s.cachedWorkflow(key, version); ok {
			return def, nil
		}
	}
	q := `SELECT definition_json, created_at FROM workflow_versions WHERE workflow_key = ?`
	args := []any{key}
	if version > 0 {
		q += ` AND version = ?`
		args = append(args, version)
	} else {
		q += ` ORDER BY version DESC LIMIT 1`
	}
	var raw, created string
	if err := s.db.QueryRowContext(ctx, q, args...).Scan(&raw, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return WorkflowDefinition{}, fmt.Errorf("workflow %s@%d not found", key, version)
		}
		return WorkflowDefinition{}, err
	}
	var def WorkflowDefinition
	if err := json.Unmarshal([]byte(raw), &def); err != nil {
		return WorkflowDefinition{}, fmt.Errorf("decode workflow %s@%d: %w", key, version, err)
	}
	def.CreatedAt = parseTime(created)
	s.cacheWorkflow(def)
	return def, nil
}

func workflowCacheKey(key string, version int) string {
	return fmt.Sprintf("%s@%d", key, version)
}

func cloneWorkflow(def WorkflowDefinition) WorkflowDefinition {
	clone := def
	clone.States = append([]WorkflowState(nil), def.States...)
	clone.Transitions = make([]WorkflowTransition, len(def.Transitions))
	for i, transition := range def.Transitions {
		clone.Transitions[i] = transition
		clone.Transitions[i].From = append([]string(nil), transition.From...)
		clone.Transitions[i].Requirements = append([]WorkflowEvidenceRequirement(nil), transition.Requirements...)
	}
	return clone
}

func (s *Store) cachedWorkflow(key string, version int) (WorkflowDefinition, bool) {
	s.workflowMu.RLock()
	defer s.workflowMu.RUnlock()
	def, ok := s.workflowCache[workflowCacheKey(key, version)]
	return cloneWorkflow(def), ok
}

func (s *Store) cacheWorkflow(def WorkflowDefinition) {
	s.workflowMu.Lock()
	defer s.workflowMu.Unlock()
	if s.workflowCache == nil {
		s.workflowCache = make(map[string]WorkflowDefinition)
	}
	s.workflowCache[workflowCacheKey(def.Key, def.Version)] = cloneWorkflow(def)
}

func (s *Store) ListWorkflows(ctx context.Context) ([]WorkflowDefinition, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT definition_json, created_at FROM workflow_versions ORDER BY workflow_key, version`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []WorkflowDefinition
	for rows.Next() {
		var raw, created string
		if err := rows.Scan(&raw, &created); err != nil {
			return nil, err
		}
		var def WorkflowDefinition
		if err := json.Unmarshal([]byte(raw), &def); err != nil {
			return nil, err
		}
		def.CreatedAt = parseTime(created)
		out = append(out, def)
	}
	return out, rows.Err()
}

func workflowState(def WorkflowDefinition, name string) (WorkflowState, bool) {
	for _, state := range def.States {
		if state.Name == name {
			return state, true
		}
	}
	return WorkflowState{}, false
}

// rederiveTurn recomputes which party a live ticket waits on, in precedence
// order: an open blocker seats nobody, then an open escalation's audience, then
// the workflow stage's turn. A terminal ticket is left alone.
func (s *Store) rederiveTurn(ctx context.Context, id int64) error {
	ticket, err := s.GetTicket(ctx, id)
	if err != nil {
		return err
	}
	if ticket.Terminal() {
		return nil
	}
	turn := TurnNone
	if def, err := s.workflowForTicket(ctx, ticket); err == nil {
		if state, ok := workflowState(def, ticket.WorkflowState); ok {
			turn = state.Turn
		}
		// safety: the edge that brought the ticket here may override the state's
		// turn, so restore what that transition seated rather than the state default.
		var lastEdge string
		if err := s.db.QueryRowContext(ctx,
			`SELECT transition_name FROM workflow_transition_occurrences
			 WHERE ticket_id = ? AND to_state = ? ORDER BY id DESC LIMIT 1`,
			id, ticket.WorkflowState).Scan(&lastEdge); err == nil {
			for i := range def.Transitions {
				if def.Transitions[i].Name == lastEdge && def.Transitions[i].Turn != "" {
					turn = def.Transitions[i].Turn
					break
				}
			}
		}
	}
	if escalation, ok, err := s.OpenEscalation(ctx, id); err != nil {
		return err
	} else if ok {
		// safety: the audience is free text, so anything that is not the owner
		// lands on the agent rather than being dropped for failing a whitelist.
		turn = NormalizeTurn(escalation.EffectiveAudience())
	}
	if blockers, err := s.OpenBlockers(ctx, id); err != nil {
		return err
	} else if len(blockers) > 0 {
		turn = TurnNone
	}
	// safety: the status guard keeps a concurrent terminal transition authoritative.
	_, err = s.db.ExecContext(ctx,
		`UPDATE tickets SET turn = ?, updated_at = ? WHERE id = ? AND status NOT IN (?, ?)`,
		turn, now(), id, StatusDone, StatusCancelled)
	return err
}

func (s *Store) releaseDependents(ctx context.Context, id int64) error {
	blocked, err := s.Blocks(ctx, id)
	if err != nil {
		return err
	}
	for _, dependent := range blocked {
		if err := s.rederiveTurn(ctx, dependent.ID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) workflowForTicket(ctx context.Context, ticket Ticket) (WorkflowDefinition, error) {
	return s.GetWorkflow(ctx, ticket.WorkflowKey, ticket.WorkflowVersion)
}

// RecordWorkflowEvidence records opaque evidence for a ticket. Re-recording a
// kind at the same revision replaces the payload and actor.
func (s *Store) RecordWorkflowEvidence(ctx context.Context, id int64, evidence WorkflowEvidence) (WorkflowEvidence, error) {
	if strings.TrimSpace(evidence.Kind) == "" {
		return WorkflowEvidence{}, errors.New("evidence kind is required")
	}
	if len(evidence.Payload) == 0 {
		evidence.Payload = json.RawMessage(`{}`)
	}
	if !json.Valid(evidence.Payload) {
		return WorkflowEvidence{}, errors.New("evidence payload must be valid JSON")
	}
	if err := s.ensureDeliveryContracts(ctx, id); err != nil {
		return WorkflowEvidence{}, err
	}
	ts := now()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO ticket_workflow_evidence (ticket_id, kind, revision, payload_json, actor, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(ticket_id, kind, revision) DO UPDATE SET payload_json = excluded.payload_json, actor = excluded.actor, created_at = excluded.created_at`,
		id, evidence.Kind, strings.TrimSpace(evidence.Revision), string(evidence.Payload), evidence.Actor, ts)
	if err != nil {
		return WorkflowEvidence{}, err
	}
	if err := s.db.QueryRowContext(ctx,
		`SELECT id, created_at FROM ticket_workflow_evidence WHERE ticket_id = ? AND kind = ? AND revision = ?`,
		id, evidence.Kind, strings.TrimSpace(evidence.Revision)).Scan(&evidence.ID, &ts); err != nil {
		return WorkflowEvidence{}, err
	}
	evidence.Ticket = TicketKey(id)
	evidence.Revision = strings.TrimSpace(evidence.Revision)
	evidence.CreatedAt = parseTime(ts)
	return evidence, nil
}

func (s *Store) missingWorkflowEvidence(ctx context.Context, id int64, requirements []WorkflowEvidenceRequirement, revision string) ([]WorkflowEvidenceRequirement, error) {
	var missing []WorkflowEvidenceRequirement
	for _, req := range requirements {
		if req.RevisionBound && strings.TrimSpace(revision) == "" {
			missing = append(missing, req)
			continue
		}
		q := `SELECT COUNT(*) FROM ticket_workflow_evidence WHERE ticket_id = ? AND kind = ?`
		args := []any{id, req.Kind}
		if req.RevisionBound {
			q += ` AND revision = ?`
			args = append(args, revision)
		}
		var count int
		if err := s.db.QueryRowContext(ctx, q, args...).Scan(&count); err != nil {
			return nil, err
		}
		if count == 0 {
			missing = append(missing, req)
		}
	}
	return missing, nil
}

// TicketTransitions discovers legal edges from the ticket's pinned definition.
// Revision only projects which revision-bound requirements are met.
func (s *Store) TicketTransitions(ctx context.Context, id int64, revision string) ([]TicketTransition, error) {
	ticket, err := s.GetTicket(ctx, id)
	if err != nil {
		return nil, err
	}
	def, err := s.workflowForTicket(ctx, ticket)
	if err != nil {
		return nil, err
	}
	var out []TicketTransition
	for _, transition := range def.Transitions {
		if !slices.Contains(transition.From, ticket.WorkflowState) {
			continue
		}
		missing, err := s.missingWorkflowEvidence(ctx, id, transition.Requirements, revision)
		if err != nil {
			return nil, err
		}
		out = append(out, TicketTransition{WorkflowTransition: transition, MissingEvidence: missing})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// TransitionTicket atomically applies a named custom-workflow edge. Retrying an
// idempotencyKey returns the original occurrence and never reapplies the edge.
// Default-workflow tickets refuse this path so their lifecycle commands stay the
// only route through the completion gate.
func (s *Store) TransitionTicket(ctx context.Context, id int64, name, revision, actor, idempotencyKey string) (WorkflowTransitionResult, error) {
	name = strings.TrimSpace(name)
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	if idempotencyKey == "" {
		return WorkflowTransitionResult{}, errors.New("idempotency key is required")
	}
	if len(idempotencyKey) > 512 {
		return WorkflowTransitionResult{}, errors.New("idempotency key must be 512 bytes or fewer")
	}
	revision = strings.TrimSpace(revision)
	actor = strings.TrimSpace(actor)
	ticket, err := s.GetTicket(ctx, id)
	if err != nil {
		return WorkflowTransitionResult{}, err
	}
	if ticket.UsesDefaultWorkflow() {
		return WorkflowTransitionResult{}, fmt.Errorf("%s uses the built-in %s@%d lifecycle; use its ticket lifecycle commands instead of a generic transition", ticket.Key, DefaultWorkflowKey, DefaultWorkflowVersion)
	}
	def, err := s.workflowForTicket(ctx, ticket)
	if err != nil {
		return WorkflowTransitionResult{}, err
	}
	var edge *WorkflowTransition
	for i := range def.Transitions {
		if def.Transitions[i].Name == name && slices.Contains(def.Transitions[i].From, ticket.WorkflowState) {
			edge = &def.Transitions[i]
			break
		}
	}
	if edge == nil {
		// safety: an exact retry may no longer be legal from the current state, so
		// the durable identity is consulted before reporting a state-based error.
		if occurrence, ok, err := s.workflowTransitionOccurrenceByKey(ctx, id, idempotencyKey); err != nil {
			return WorkflowTransitionResult{}, err
		} else if ok {
			return s.replayWorkflowTransition(ctx, ticket, occurrence, name, revision, actor)
		}
		return WorkflowTransitionResult{}, fmt.Errorf("%s cannot transition %q from %s", ticket.Key, name, ticket.WorkflowState)
	}
	missing, err := s.missingWorkflowEvidence(ctx, id, edge.Requirements, revision)
	if err != nil {
		return WorkflowTransitionResult{}, err
	}
	if len(missing) > 0 {
		kinds := make([]string, len(missing))
		for i, req := range missing {
			kinds[i] = req.Kind
			if req.RevisionBound {
				kinds[i] += "@" + strings.TrimSpace(revision)
			}
		}
		return WorkflowTransitionResult{}, fmt.Errorf("%s transition %q is missing evidence: %s", ticket.Key, name, strings.Join(kinds, ", "))
	}
	destination, _ := workflowState(def, edge.To)
	turn := edge.Turn
	if turn == "" {
		turn = destination.Turn
	}
	// safety: authoritative even for a definition published before contradictory
	// queue/turn metadata was rejected.
	if destination.Terminal {
		turn = TurnNone
	}
	openBlockers, err := s.OpenBlockers(ctx, id)
	if err != nil {
		return WorkflowTransitionResult{}, err
	}
	if len(openBlockers) > 0 {
		turn = TurnNone
	}
	conn, err := s.beginWriteConn(ctx)
	if err != nil {
		return WorkflowTransitionResult{}, err
	}
	defer func() { _ = conn.Close() }()
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
		}
	}()
	if occurrence, ok, err := workflowTransitionOccurrenceByKey(ctx, conn, id, idempotencyKey); err != nil {
		return WorkflowTransitionResult{}, err
	} else if ok {
		if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
			return WorkflowTransitionResult{}, err
		}
		committed = true
		if err := conn.Close(); err != nil {
			return WorkflowTransitionResult{}, err
		}
		return s.replayWorkflowTransition(ctx, ticket, occurrence, name, revision, actor)
	}
	if destination.Terminal && edge.To != StatusCancelled {
		missingStages, err := deliveryCompletionBlockersWith(ctx, conn, id)
		if err != nil {
			return WorkflowTransitionResult{}, err
		}
		if len(missingStages) > 0 {
			return WorkflowTransitionResult{}, fmt.Errorf("%s transition %q is %w: %s", ticket.Key, name, ErrDeliveryDispositions, strings.Join(missingStages, ", "))
		}
	}
	queueSets := ""
	if destination.Terminal || (destination.Queue != "now" && destination.Queue != "next") {
		queueSets = ", rank = NULL, defer_reason = ''"
	}
	if err := clearTicketSnoozeWith(ctx, conn, id, actor); err != nil {
		return WorkflowTransitionResult{}, err
	}
	res, err := conn.ExecContext(ctx,
		`UPDATE tickets SET workflow_state = ?, status = ?, turn = ?, updated_at = ?`+queueSets+`
		 WHERE id = ? AND workflow_key = ? AND workflow_version = ? AND workflow_state = ?`,
		edge.To, edge.To, turn, now(), id, ticket.WorkflowKey, ticket.WorkflowVersion, ticket.WorkflowState)
	if err != nil {
		return WorkflowTransitionResult{}, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return WorkflowTransitionResult{}, fmt.Errorf("%s workflow state changed while transition %q was applying", ticket.Key, name)
	}
	if destination.Name == StatusInFlight {
		contractTicket, err := deliveryTicketSnapshotWith(ctx, conn, id)
		if err != nil {
			return WorkflowTransitionResult{}, err
		}
		if _, err := activateDeliveryContractsWith(ctx, conn, contractTicket); err != nil {
			return WorkflowTransitionResult{}, fmt.Errorf("activate delivery contracts for %s: %w", ticket.Key, err)
		}
	}
	ts := now()
	insert, err := conn.ExecContext(ctx,
		`INSERT INTO workflow_transition_occurrences
		 (ticket_id, workflow_key, workflow_version, transition_name, from_state, to_state, revision, actor, idempotency_key, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, ticket.WorkflowKey, ticket.WorkflowVersion, name, ticket.WorkflowState, edge.To, revision, actor, idempotencyKey, ts)
	if err != nil {
		return WorkflowTransitionResult{}, err
	}
	occurrenceID, err := insert.LastInsertId()
	if err != nil {
		return WorkflowTransitionResult{}, err
	}
	if err := recordEventWith(ctx, conn, id, EventWorkflow, ticket.WorkflowState, edge.To, actor, ""); err != nil {
		return WorkflowTransitionResult{}, err
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return WorkflowTransitionResult{}, err
	}
	committed = true
	if err := conn.Close(); err != nil {
		return WorkflowTransitionResult{}, err
	}
	occurrence := WorkflowTransitionOccurrence{
		ID: occurrenceID, Ticket: ticket.Key, WorkflowKey: ticket.WorkflowKey,
		WorkflowVersion: ticket.WorkflowVersion, TransitionName: name, FromState: ticket.WorkflowState,
		ToState: edge.To, Revision: revision, Actor: actor, IdempotencyKey: idempotencyKey, CreatedAt: parseTime(ts),
	}
	if err := s.afterWorkflowTransition(ctx, id, occurrence, destination); err != nil {
		return WorkflowTransitionResult{}, err
	}
	updated, err := s.GetTicket(ctx, id)
	return WorkflowTransitionResult{Ticket: updated, Occurrence: occurrence}, err
}

type workflowOccurrenceQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func workflowTransitionOccurrenceByKey(ctx context.Context, q workflowOccurrenceQuerier, id int64, key string) (WorkflowTransitionOccurrence, bool, error) {
	var occurrence WorkflowTransitionOccurrence
	var created string
	err := q.QueryRowContext(ctx, `SELECT id, workflow_key, workflow_version, transition_name, from_state, to_state, revision, actor, idempotency_key, created_at
		FROM workflow_transition_occurrences WHERE ticket_id = ? AND idempotency_key = ?`, id, key).
		Scan(&occurrence.ID, &occurrence.WorkflowKey, &occurrence.WorkflowVersion, &occurrence.TransitionName,
			&occurrence.FromState, &occurrence.ToState, &occurrence.Revision, &occurrence.Actor, &occurrence.IdempotencyKey, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return WorkflowTransitionOccurrence{}, false, nil
	}
	if err != nil {
		return WorkflowTransitionOccurrence{}, false, err
	}
	occurrence.Ticket = TicketKey(id)
	occurrence.CreatedAt = parseTime(created)
	return occurrence, true, nil
}

func (s *Store) workflowTransitionOccurrenceByKey(ctx context.Context, id int64, key string) (WorkflowTransitionOccurrence, bool, error) {
	return workflowTransitionOccurrenceByKey(ctx, s.db, id, key)
}

func (s *Store) replayWorkflowTransition(ctx context.Context, ticket Ticket, occurrence WorkflowTransitionOccurrence, name, revision, actor string) (WorkflowTransitionResult, error) {
	if occurrence.WorkflowKey != ticket.WorkflowKey || occurrence.WorkflowVersion != ticket.WorkflowVersion ||
		occurrence.TransitionName != name || occurrence.Revision != revision || occurrence.Actor != actor {
		return WorkflowTransitionResult{}, fmt.Errorf("%s idempotency key %q is already bound to %s@%d transition %q at revision %q by %q", ticket.Key, occurrence.IdempotencyKey, occurrence.WorkflowKey, occurrence.WorkflowVersion, occurrence.TransitionName, occurrence.Revision, occurrence.Actor)
	}
	def, err := s.GetWorkflow(ctx, occurrence.WorkflowKey, occurrence.WorkflowVersion)
	if err != nil {
		return WorkflowTransitionResult{}, err
	}
	destination, _ := workflowState(def, occurrence.ToState)
	if err := s.afterWorkflowTransition(ctx, ticket.ID, occurrence, destination); err != nil {
		return WorkflowTransitionResult{}, err
	}
	updated, err := s.GetTicket(ctx, ticket.ID)
	return WorkflowTransitionResult{Ticket: updated, Occurrence: occurrence, Replayed: true}, err
}

func (s *Store) afterWorkflowTransition(ctx context.Context, id int64, occurrence WorkflowTransitionOccurrence, destination WorkflowState) error {
	_ = occurrence
	if destination.Terminal {
		return s.releaseDependents(ctx, id)
	}
	// safety: the transition write knows the edge's turn and open blockers but
	// not a standing escalation, whose audience must survive the state change.
	if _, ok, err := s.OpenEscalation(ctx, id); err != nil {
		return err
	} else if ok {
		return s.rederiveTurn(ctx, id)
	}
	return nil
}

func (s *Store) ListWorkflowTransitionOccurrences(ctx context.Context, id, afterID int64) ([]WorkflowTransitionOccurrence, error) {
	if afterID < 0 {
		return nil, errors.New("transition occurrence cursor cannot be negative")
	}
	if _, err := s.GetTicket(ctx, id); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, workflow_key, workflow_version, transition_name, from_state, to_state, revision, actor, idempotency_key, created_at
		FROM workflow_transition_occurrences WHERE ticket_id = ? AND id > ? ORDER BY id`, id, afterID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	occurrences := make([]WorkflowTransitionOccurrence, 0)
	for rows.Next() {
		var occurrence WorkflowTransitionOccurrence
		var created string
		if err := rows.Scan(&occurrence.ID, &occurrence.WorkflowKey, &occurrence.WorkflowVersion, &occurrence.TransitionName,
			&occurrence.FromState, &occurrence.ToState, &occurrence.Revision, &occurrence.Actor, &occurrence.IdempotencyKey, &created); err != nil {
			return nil, err
		}
		occurrence.Ticket, occurrence.CreatedAt = TicketKey(id), parseTime(created)
		occurrences = append(occurrences, occurrence)
	}
	return occurrences, rows.Err()
}
