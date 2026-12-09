// Package work is bitwing's central work ledger for tickets, findings, groups,
// chores, and delivery contracts.
package work

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Ticket statuses. A status marks where the work rests and is orthogonal to
// turn: any status may carry any turn. Review, test, documentation and release
// are delivery contract stages, not statuses, because they interleave.
const (
	StatusTriage    = "triage"
	StatusReady     = "ready"
	StatusInFlight  = "in_flight"
	StatusDone      = "done"
	StatusCancelled = "cancelled"
)

// TicketStatuses lists valid ticket statuses in lifecycle order.
var TicketStatuses = []string{StatusTriage, StatusReady, StatusInFlight, StatusDone, StatusCancelled}

// isPendingAction reports whether a status occupies the ranked dispatch band.
// Only these statuses hold a queue rank, so leaving the band clears it.
func isPendingAction(status string) bool {
	switch status {
	case StatusReady, StatusInFlight:
		return true
	default:
		return false
	}
}

// Ticket turns name which of the two parties -- the human leading the work or
// the agent driving it -- is expected to act next. Consumers read this one
// field rather than re-deriving the gates.
const (
	// TurnNone means neither party is expected to act: blocked by an open
	// dependency, or terminal.
	TurnNone  = ""
	TurnAgent = "agent"
	// TurnOwner is the human as a party, never a username.
	TurnOwner = "owner"
)

var Turns = []string{TurnNone, TurnAgent, TurnOwner}

// TurnFilterNone is the wire spelling for the empty turn in a comma-separated
// filter, which cannot carry an empty element.
const TurnFilterNone = "none"

var TurnFilterValues = []string{TurnAgent, TurnOwner, TurnFilterNone}

// ValidateTurnFilter rejects a turn filter outside the two-party vocabulary,
// naming what is accepted.
func ValidateTurnFilter(raw string) error {
	for part := range strings.SplitSeq(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" || slices.Contains(TurnFilterValues, part) {
			continue
		}
		return fmt.Errorf("invalid turn %q: use %s", part, strings.Join(TurnFilterValues, ", "))
	}
	return nil
}

// NormalizeTurn collapses a free-form party name onto the two-party vocabulary:
// empty stays none, "owner" stays the human, anything else is the agent's turn.
func NormalizeTurn(party string) string {
	switch strings.TrimSpace(party) {
	case "":
		return TurnNone
	case TurnOwner:
		return TurnOwner
	default:
		return TurnAgent
	}
}

const PriorityP0 = "P0"

// Priorities lists valid ticket priorities, highest first.
var Priorities = []string{PriorityP0, "P1", "P2", "P3"}

// Efforts lists valid ticket effort sizes, smallest first. Empty means
// unestimated.
var Efforts = []string{"XS", "S", "M", "L", "XL"}

// Ticket link types. LinkBlocks is directional -- from blocks to, and the
// blocked-by inverse is derived, never stored -- while LinkRelates is symmetric
// and carries no behavior.
const (
	LinkBlocks  = "blocks"
	LinkRelates = "relates"
)

var LinkTypes = []string{LinkBlocks, LinkRelates}

const (
	EventStatus = "status"
	EventGroup  = "group"
	// EventTurn records a handoff between the agent and the human with the status
	// unchanged; no status event marks it, since the ticket stays in_flight.
	EventTurn = "turn"
)

// TicketEvent is an append-only record of one lifecycle transition on a ticket.
// From and To carry the before/after values for the kind. AuthorizedBy names
// the human who authorized a delegated owner move and is empty for a
// self-authorized one.
type TicketEvent struct {
	ID           int64     `json:"id"`
	TicketKey    string    `json:"ticket"`
	Kind         string    `json:"kind"`
	From         string    `json:"from,omitempty"`
	To           string    `json:"to,omitempty"`
	Actor        string    `json:"actor,omitempty"`
	AuthorizedBy string    `json:"authorized_by,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// ErrTicketNotFound reports that a ticket id names no row. Its text reads as
// the tail of the message that wraps it, so a wrapped key stays one sentence;
// match it with errors.Is rather than on that text.
var ErrTicketNotFound = errors.New("not found")

// Ticket is a unit of work tracked outside any single repository.
type Ticket struct {
	SnoozedUntil          *time.Time `json:"snoozed_until,omitempty"`
	EffectiveSnoozedUntil *time.Time `json:"effective_snoozed_until,omitempty"`
	SnoozedByGroup        string     `json:"snoozed_by_group,omitempty"`
	ID                    int64      `json:"-"`
	Key                   string     `json:"id"`
	Title                 string     `json:"title"`
	Body                  string     `json:"body,omitempty"`
	Status                string     `json:"status"`
	// WorkflowKey and WorkflowVersion pin the immutable state-machine definition;
	// Status mirrors WorkflowState for the built-in lifecycle commands.
	WorkflowKey     string         `json:"workflow_key"`
	WorkflowVersion int            `json:"workflow_version"`
	WorkflowState   string         `json:"workflow_state"`
	WorkflowMeta    *WorkflowState `json:"workflow_metadata,omitempty"`
	Priority        string         `json:"priority"`
	Effort          string         `json:"effort,omitempty"`
	Repo            string         `json:"repo,omitempty"`
	Labels          []string       `json:"labels,omitempty"`
	Group           string         `json:"group,omitempty"`
	// DuplicateOf, when non-empty, is the canonical ticket this one was closed as
	// a duplicate of. It is a one-time redirect pointer, not a link-table edge.
	DuplicateOf string `json:"duplicate_of,omitempty"`
	// Rank is the ticket's manual position in the unified work queue; lower comes
	// first, nil is unranked and orders after ranked tickets by priority. It
	// clears when the ticket leaves the pending-action band.
	Rank *int `json:"rank,omitempty"`
	// DeferReason marks a triage ticket deliberately set aside. It and Rank are
	// mutually exclusive; it clears when the ticket leaves triage.
	DeferReason string `json:"defer_reason,omitempty"`
	// CancelReason records why a ticket was cancelled, in the canceller's own
	// words. It clears when the ticket leaves cancelled.
	CancelReason string `json:"cancel_reason,omitempty"`
	// BlockedBy lists the keys of open tickets that block this one. Derived at
	// read time, populated only where the open-blocker state matters.
	BlockedBy []string `json:"blocked_by,omitempty"`
	// Duplicates lists tickets closed as duplicates of this one, oldest first.
	// Derived at read time, populated only on ticket show.
	Duplicates []string `json:"duplicates,omitempty"`
	// Score is the computed advisory priority score and its term breakdown.
	// Derived at read time, populated only where queue ordering matters.
	Score *Score `json:"score,omitempty"`
	// Awaiting lists what this ticket waits on from a human and since when.
	// Derived at read time, populated only on ticket show.
	Awaiting []AwaitingHuman `json:"awaiting,omitempty"`
	// Turn names which party is expected to act next. Unlike the derived fields
	// it is stored: a single writer rewrites it on every transition, blocker
	// change and escalation move, so there is no second projection to drift.
	Turn string `json:"turn,omitempty"`
	// DueAt is an optional plain date feeding the due-soon score term and the
	// overdue signal. Only the calendar day is meaningful, not the time of day.
	DueAt *time.Time `json:"due_at,omitempty"`
	// AcknowledgedAt records after-the-fact human acknowledgement of finished
	// work. No agent sets it and nothing gates on it.
	AcknowledgedAt *time.Time `json:"acknowledged_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	LastActivityAt *time.Time `json:"last_activity_at,omitempty"`
}

// UsesDefaultWorkflow reports whether the ticket is governed by Bitwing's
// built-in lifecycle. Custom workflows use explicit transitions.
func (t Ticket) UsesDefaultWorkflow() bool {
	return t.WorkflowKey == DefaultWorkflowKey && t.WorkflowVersion == DefaultWorkflowVersion
}

// DateLayout is the plain calendar date bitwing accepts and emits for due dates.
const DateLayout = "2006-01-02"

// ParseDueDate parses a plain calendar date (2006-01-02) into a time at UTC
// midnight.
func ParseDueDate(s string) (time.Time, error) {
	t, err := time.ParseInLocation(DateLayout, strings.TrimSpace(s), time.UTC)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid due date %q: expected a plain date like 2026-01-31", s)
	}
	return t, nil
}

func dateUTC(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// dayDelta returns whole days from now's calendar day to due's. Both are
// reduced to UTC days, so the result counts date boundaries, not elapsed hours.
func dayDelta(due, now time.Time) int {
	return int(dateUTC(due).Sub(dateUTC(now)).Hours()) / 24
}

// Overdue reports whether the ticket has a due date strictly before now's
// calendar day.
func (t Ticket) Overdue(now time.Time) bool {
	return t.DueAt != nil && dayDelta(*t.DueAt, now) < 0
}

// Terminal reports the pinned workflow state's terminal metadata, falling back
// to status for tickets not yet migrated to a workflow pin.
func (t Ticket) Terminal() bool {
	if t.WorkflowMeta != nil {
		return t.WorkflowMeta.Terminal
	}
	return t.Status == StatusDone || t.Status == StatusCancelled
}

// Comment is an append-only note on a ticket, written by a person or agent.
type Comment struct {
	ID        int64     `json:"id"`
	TicketKey string    `json:"ticket"`
	Author    string    `json:"author"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

// TicketLink is a typed edge between two tickets. For a blocks link From blocks
// To; a symmetric relates pair is stored once, with the lower key as From.
type TicketLink struct {
	From      string    `json:"from"`
	To        string    `json:"to"`
	Type      string    `json:"type"`
	CreatedAt time.Time `json:"created_at"`
}

// DefaultKeyPrefix is the tracker-wide ticket key prefix a database carries
// until an operator configures its own.
const DefaultKeyPrefix = "BW"

var (
	activeKeyPrefixMu sync.RWMutex
	activeKeyPrefix   = DefaultKeyPrefix
)

// ActiveKeyPrefix returns the ticket key prefix this process formats keys with:
// DefaultKeyPrefix until Store.Open loads the opened database's configured one.
func ActiveKeyPrefix() string {
	activeKeyPrefixMu.RLock()
	defer activeKeyPrefixMu.RUnlock()
	return activeKeyPrefix
}

// SetActiveKeyPrefix sets the process-wide prefix TicketKey and ParseTicketKey
// use. The prefix is uppercased by ValidateKeyPrefix before it reaches here.
func SetActiveKeyPrefix(prefix string) {
	activeKeyPrefixMu.Lock()
	defer activeKeyPrefixMu.Unlock()
	if prefix == "" {
		prefix = DefaultKeyPrefix
	}
	activeKeyPrefix = prefix
}

// TicketKey formats a numeric ticket ID as its user-facing key: the active
// tracker prefix, a hyphen, and the id.
func TicketKey(id int64) string { return fmt.Sprintf("%s-%d", ActiveKeyPrefix(), id) }

// ParseTicketKey accepts a key carrying the active tracker prefix, in either
// case, or a bare decimal id, and returns the numeric ID.
func ParseTicketKey(s string) (int64, error) {
	prefix := ActiveKeyPrefix()
	t := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(s)), prefix+"-")
	id, err := strconv.ParseInt(t, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("invalid ticket id %q: expected %s-<n> or <n>", s, prefix)
	}
	return id, nil
}

// ResolveTicketKey turns a user-supplied key into a ticket id. Every CLI flag
// and API route resolves through it, so the accepted forms live in one place.
func (s *Store) ResolveTicketKey(_ context.Context, raw string) (int64, error) {
	return ParseTicketKey(raw)
}

// ValidateKeyPrefix normalizes a tracker key prefix to uppercase and rejects
// shapes that are not a bare alphabetic-leading name or that collide with the
// reserved group prefix "G".
func ValidateKeyPrefix(prefix string) (string, error) {
	p := strings.ToUpper(strings.TrimSpace(prefix))
	if !isNamespaceShape(p) {
		return "", fmt.Errorf("invalid key prefix %q: use a bare name like BW or PAY (a letter followed by letters or digits)", prefix)
	}
	if p == "G" {
		return "", fmt.Errorf("key prefix %q is reserved: G names groups", prefix)
	}
	return p, nil
}

func isNamespaceShape(ns string) bool {
	if ns == "" {
		return false
	}
	for i, r := range ns {
		switch {
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}

func validateOneOf(kind, v string, allowed []string) error {
	if slices.Contains(allowed, v) {
		return nil
	}
	return fmt.Errorf("invalid %s %q: must be one of %s", kind, v, strings.Join(allowed, ", "))
}
