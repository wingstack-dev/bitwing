package ledger

import "github.com/wingstack-dev/bitwing/backend/internal/work"

// Local runs every operation against the store in this process. It is the one
// place an operation's logic lives: the HTTP server serves a Local, and Client
// mirrors its methods.
type Local struct {
	store *work.Store
}

// NewLocal wraps an open store; Close closes it.
func NewLocal(s *work.Store) *Local { return &Local{store: s} }

// Store is the underlying store, for local-only callers that need raw access.
func (l *Local) Store() *work.Store { return l.store }

func (l *Local) Close() error { return l.store.Close() }

var _ Ledger = (*Local)(nil)
