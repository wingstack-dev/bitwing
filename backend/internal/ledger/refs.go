package ledger

import "context"

// RefOps resolve the keys a caller types into the identities the ledger owns.
type RefOps interface {
	// ResolveTicket finds a ticket by any accepted spelling of its key and
	// answers with the canonical one.
	ResolveTicket(ctx context.Context, req ResolveTicketRequest) (ResolveTicketResponse, error)
	// GroupKey confirms a group exists and answers with its canonical key.
	GroupKey(ctx context.Context, req GroupKeyRequest) (GroupKeyResponse, error)
}

type ResolveTicketRequest struct {
	Key string `json:"key"`
}

type ResolveTicketResponse struct {
	ID  int64  `json:"id"`
	Key string `json:"key"`
	// Group is the key of the group the ticket belongs to, empty when none.
	Group string `json:"group,omitempty"`
}

type GroupKeyRequest struct {
	ID int64 `json:"id"`
}

type GroupKeyResponse struct {
	Key string `json:"key"`
}

func (l *Local) ResolveTicket(ctx context.Context, req ResolveTicketRequest) (ResolveTicketResponse, error) {
	id, err := l.store.ResolveTicketKey(ctx, req.Key)
	if err != nil {
		return ResolveTicketResponse{}, Invalid(err)
	}
	t, err := l.store.GetTicket(ctx, id)
	if err != nil {
		return ResolveTicketResponse{}, Fail(KindInternal, err)
	}
	g, err := l.store.TicketGroup(ctx, id)
	if err != nil {
		return ResolveTicketResponse{}, err
	}
	resp := ResolveTicketResponse{ID: t.ID, Key: t.Key}
	if g.ID != 0 {
		resp.Group = g.Key
	}
	return resp, nil
}

func (l *Local) GroupKey(ctx context.Context, req GroupKeyRequest) (GroupKeyResponse, error) {
	g, err := l.store.GetGroup(ctx, req.ID)
	if err != nil {
		return GroupKeyResponse{}, Fail(KindInternal, err)
	}
	return GroupKeyResponse{Key: g.Key}, nil
}
