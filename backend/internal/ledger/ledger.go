// Package ledger is the operation-level contract over the work ledger: one
// method per verb, each taking a single request and returning a single
// response. Local runs an operation against the SQLite store in one process,
// so a verb that makes several store calls stays one atomic unit; Client sends
// the same operation to a remote bitwing in one HTTP round trip. The client and
// the server dispatch are generated from Ledger, so an operation exists on
// every transport or on none.
package ledger

import "io"

// Ledger is every operation a routed command can perform. Each domain
// interface lives in its own file beside its request and response types, and
// Local implements it in that same file.
//
// cmd/ledgergen requires every method to have the shape
//
//	Name(ctx context.Context, req NameRequest) (NameResponse, error)
//
// and rejects anything else, so a variadic or multi-value signature cannot
// reach the wire.
type Ledger interface {
	RefOps
	TicketOps
	TicketDetailOps
	GroupOps
	FindingOps
	ChoreOps
	ChecklistOps
	DeliveryOps
	EscalationOps
	InfoOps
	LandingOps
	io.Closer
}
