package ledger

import (
	"errors"
	"net/http"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// Kind classifies an operation failure so it survives the wire: the server
// sends the kind, the client rebuilds the same sentinel from it, and errors.Is
// answers the same on both sides.
type Kind string

const (
	KindInvalid      Kind = "invalid"
	KindNotFound     Kind = "not_found"
	KindConflict     Kind = "conflict"
	KindInternal     Kind = "internal"
	KindUnauthorized Kind = "unauthorized"
	// KindRoutingLoop: the server forwards its own ledger elsewhere, so a
	// forwarded call arriving there has nowhere to go.
	KindRoutingLoop Kind = "routing_loop"
	// KindUnreachable is set by the client alone when no response arrived.
	KindUnreachable Kind = "unreachable"

	KindTicketNotFound      Kind = "ticket_not_found"
	KindGroupNotFound       Kind = "group_not_found"
	KindExtNotFound         Kind = "ext_not_found"
	KindChecklistNotFound   Kind = "checklist_not_found"
	KindChecklistConflict   Kind = "checklist_conflict"
	KindChoreOutcomeMissing Kind = "chore_outcome_missing"
	KindDeliveryUnsettled   Kind = "delivery_dispositions"
	KindNoDeliveryProfile   Kind = "no_delivery_profile"
)

// sentinels pairs each kind that stands for a work sentinel with it. A verb
// that branches on a new sentinel adds one row here and nothing else.
var sentinels = map[Kind]error{
	KindTicketNotFound:      work.ErrTicketNotFound,
	KindGroupNotFound:       work.ErrGroupNotFound,
	KindExtNotFound:         work.ErrExtNotFound,
	KindChecklistNotFound:   work.ErrChecklistNotFound,
	KindChecklistConflict:   work.ErrChecklistConflict,
	KindChoreOutcomeMissing: work.ErrChoreOutcomeMissing,
	KindDeliveryUnsettled:   work.ErrDeliveryDispositions,
	KindNoDeliveryProfile:   work.ErrNoMatchingDeliveryProfile,
}

// Error is a classified operation failure. An operation returns one to name
// its kind; the client returns one for every remote failure, wrapping the
// sentinel the kind stands for so errors.Is still matches.
type Error struct {
	Kind    Kind   `json:"kind"`
	Message string `json:"error"`
	cause   error
}

func (e *Error) Error() string { return e.Message }
func (e *Error) Unwrap() error { return e.cause }

// Fail classifies err. An err that is already an *Error keeps its kind, and
// one that wraps a work sentinel keeps the sentinel's kind, so a caller that
// classifies a whole store call as not-found cannot strip a sentinel the
// client needs to rebuild.
func Fail(kind Kind, err error) error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) {
		return err
	}
	if k := sentinelKind(err); k != "" {
		kind = k
	}
	return &Error{Kind: kind, Message: err.Error(), cause: err}
}

// sentinelKind names the kind of the work sentinel err wraps, or "".
func sentinelKind(err error) Kind {
	for kind, sentinel := range sentinels {
		if errors.Is(err, sentinel) {
			return kind
		}
	}
	return ""
}

func Invalid(err error) error  { return Fail(KindInvalid, err) }
func NotFound(err error) error { return Fail(KindNotFound, err) }
func Conflict(err error) error { return Fail(KindConflict, err) }

// KindOf reads the kind off err: its own when classified, the sentinel's when
// it wraps one, internal otherwise.
func KindOf(err error) Kind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	if k := sentinelKind(err); k != "" {
		return k
	}
	return KindInternal
}

// fromWire rebuilds the error a server reported.
func fromWire(kind Kind, message string) *Error {
	return &Error{Kind: kind, Message: message, cause: sentinels[kind]}
}

func statusOf(kind Kind) int {
	switch kind {
	case KindInvalid:
		return http.StatusBadRequest
	case KindNotFound, KindTicketNotFound, KindGroupNotFound, KindExtNotFound, KindChecklistNotFound, KindChoreOutcomeMissing, KindNoDeliveryProfile:
		return http.StatusNotFound
	case KindConflict, KindDeliveryUnsettled, KindChecklistConflict:
		return http.StatusConflict
	case KindUnauthorized:
		return http.StatusUnauthorized
	case KindRoutingLoop:
		return http.StatusMisdirectedRequest
	default:
		return http.StatusInternalServerError
	}
}
