package ledger

import (
	"context"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// GroupOps collect related tickets under a nestable group whose status is
// independent of its members. Every operation takes the keys a caller types
// and resolves them here, so a remote caller spends one round trip on a verb
// however many records it touches.
type GroupOps interface {
	// CreateGroup opens a group, under Parent when one is named.
	CreateGroup(ctx context.Context, req CreateGroupRequest) (CreateGroupResponse, error)
	// ShowGroup reads one group with its tickets and child groups, cancelled
	// members included.
	ShowGroup(ctx context.Context, req ShowGroupRequest) (ShowGroupResponse, error)
	// ListGroups reads the subtree under Group, or every root tree when Group
	// is empty.
	ListGroups(ctx context.Context, req ListGroupsRequest) (ListGroupsResponse, error)
	// EditGroup applies the fields the caller set and leaves the rest alone.
	EditGroup(ctx context.Context, req EditGroupRequest) (EditGroupResponse, error)
	// SetGroupStatus moves a group's own status, which no member changes.
	SetGroupStatus(ctx context.Context, req SetGroupStatusRequest) (SetGroupStatusResponse, error)
	// AddGroupTickets moves every named ticket into the group as one unit, so a
	// key that does not resolve leaves the membership untouched.
	AddGroupTickets(ctx context.Context, req AddGroupTicketsRequest) (AddGroupTicketsResponse, error)
	// RemoveGroupTicket detaches a ticket from whichever group holds it, and
	// succeeds when it is already ungrouped.
	RemoveGroupTicket(ctx context.Context, req RemoveGroupTicketRequest) (RemoveGroupTicketResponse, error)
}

// CreateGroupRequest describes a new group. Parent is a group key; an empty
// Repo is inherited from the parent.
type CreateGroupRequest struct {
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Parent      string   `json:"parent,omitempty"`
	Repo        string   `json:"repo,omitempty"`
	Labels      []string `json:"labels,omitempty"`
}

// CreateGroupResponse carries the stored group, its key assigned.
type CreateGroupResponse struct {
	Group work.Group `json:"group"`
}

func (l *Local) CreateGroup(ctx context.Context, req CreateGroupRequest) (CreateGroupResponse, error) {
	g := work.Group{Title: req.Title, Description: req.Description, Repo: req.Repo, Labels: req.Labels}
	if req.Parent != "" {
		pid, err := work.ParseGroupKey(req.Parent)
		if err != nil {
			return CreateGroupResponse{}, Invalid(err)
		}
		g.ParentID = pid
	}
	created, err := l.store.CreateGroup(ctx, g)
	if err != nil {
		return CreateGroupResponse{}, Invalid(err)
	}
	return CreateGroupResponse{Group: created}, nil
}

// ShowGroupRequest names the group to read.
type ShowGroupRequest struct {
	Group string `json:"group"`
}

// ShowGroupResponse carries the group and everything under it.
type ShowGroupResponse struct {
	Node work.GroupNode `json:"node"`
}

func (l *Local) ShowGroup(ctx context.Context, req ShowGroupRequest) (ShowGroupResponse, error) {
	gid, err := work.ParseGroupKey(req.Group)
	if err != nil {
		return ShowGroupResponse{}, Invalid(err)
	}
	node, err := l.store.GroupTree(ctx, gid, true)
	if err != nil {
		return ShowGroupResponse{}, Fail(KindInternal, err)
	}
	return ShowGroupResponse{Node: node}, nil
}

// ListGroupsRequest selects the trees to read. Group narrows to one subtree,
// where Snooze does not apply because the caller asked for that group by name.
type ListGroupsRequest struct {
	Group            string `json:"group,omitempty"`
	IncludeCancelled bool   `json:"include_cancelled,omitempty"`
	Snooze           string `json:"snooze,omitempty"`
}

// ListGroupsResponse carries the trees, each with its members nested.
type ListGroupsResponse struct {
	Nodes []work.GroupNode `json:"nodes"`
}

func (l *Local) ListGroups(ctx context.Context, req ListGroupsRequest) (ListGroupsResponse, error) {
	if req.Group != "" {
		gid, err := work.ParseGroupKey(req.Group)
		if err != nil {
			return ListGroupsResponse{}, Invalid(err)
		}
		node, err := l.store.GroupTree(ctx, gid, req.IncludeCancelled)
		if err != nil {
			return ListGroupsResponse{}, Fail(KindInternal, err)
		}
		return ListGroupsResponse{Nodes: []work.GroupNode{node}}, nil
	}
	nodes, err := l.store.GroupRoots(ctx, work.GroupFilter{
		IncludeCancelled: req.IncludeCancelled,
		Snooze:           work.SnoozeFilter(req.Snooze),
	})
	if err != nil {
		return ListGroupsResponse{}, Invalid(err)
	}
	return ListGroupsResponse{Nodes: nodes}, nil
}

// EditGroupRequest names a group and the fields to change. A nil field is
// unchanged; a non-nil one is written, so a pointer to "" clears the repo and a
// non-nil Labels replaces the whole set.
type EditGroupRequest struct {
	Group       string    `json:"group"`
	Title       *string   `json:"title,omitempty"`
	Description *string   `json:"description,omitempty"`
	Repo        *string   `json:"repo,omitempty"`
	Labels      *[]string `json:"labels,omitempty"`
}

// EditGroupResponse carries the group as it now stands.
type EditGroupResponse struct {
	Group work.Group `json:"group"`
}

func (l *Local) EditGroup(ctx context.Context, req EditGroupRequest) (EditGroupResponse, error) {
	gid, err := work.ParseGroupKey(req.Group)
	if err != nil {
		return EditGroupResponse{}, Invalid(err)
	}
	updated, err := l.store.UpdateGroup(ctx, gid, work.GroupUpdate{
		Title:       req.Title,
		Description: req.Description,
		Repo:        req.Repo,
		Labels:      req.Labels,
	})
	if err != nil {
		return EditGroupResponse{}, Invalid(err)
	}
	return EditGroupResponse{Group: updated}, nil
}

// SetGroupStatusRequest names a group and the status to give it.
type SetGroupStatusRequest struct {
	Group  string `json:"group"`
	Status string `json:"status"`
}

// SetGroupStatusResponse carries the group at its new status.
type SetGroupStatusResponse struct {
	Group work.Group `json:"group"`
}

func (l *Local) SetGroupStatus(ctx context.Context, req SetGroupStatusRequest) (SetGroupStatusResponse, error) {
	gid, err := work.ParseGroupKey(req.Group)
	if err != nil {
		return SetGroupStatusResponse{}, Invalid(err)
	}
	updated, err := l.store.UpdateGroup(ctx, gid, work.GroupUpdate{Status: &req.Status})
	if err != nil {
		return SetGroupStatusResponse{}, Invalid(err)
	}
	return SetGroupStatusResponse{Group: updated}, nil
}

// AddGroupTicketsRequest names the group and the tickets to move into it, in
// whatever spelling the caller typed them.
type AddGroupTicketsRequest struct {
	Group   string   `json:"group"`
	Tickets []string `json:"tickets"`
	Actor   string   `json:"actor,omitempty"`
}

// AddGroupTicketsResponse carries the canonical keys of the group and of every
// ticket now in it, in the order they were named.
type AddGroupTicketsResponse struct {
	Group   string   `json:"group"`
	Tickets []string `json:"tickets"`
}

func (l *Local) AddGroupTickets(ctx context.Context, req AddGroupTicketsRequest) (AddGroupTicketsResponse, error) {
	gid, err := work.ParseGroupKey(req.Group)
	if err != nil {
		return AddGroupTicketsResponse{}, Invalid(err)
	}
	ids := make([]int64, 0, len(req.Tickets))
	keys := make([]string, 0, len(req.Tickets))
	for _, raw := range req.Tickets {
		tid, err := l.store.ResolveTicketKey(ctx, raw)
		if err != nil {
			return AddGroupTicketsResponse{}, Invalid(err)
		}
		ids = append(ids, tid)
		keys = append(keys, work.TicketKey(tid))
	}
	if err := l.store.UpdateGroupTickets(ctx, gid, ids, nil, req.Actor); err != nil {
		return AddGroupTicketsResponse{}, Invalid(err)
	}
	return AddGroupTicketsResponse{Group: work.GroupKey(gid), Tickets: keys}, nil
}

// RemoveGroupTicketRequest names the ticket to detach.
type RemoveGroupTicketRequest struct {
	Ticket string `json:"ticket"`
	Actor  string `json:"actor,omitempty"`
}

// RemoveGroupTicketResponse carries the canonical key of the detached ticket.
type RemoveGroupTicketResponse struct {
	Ticket string `json:"ticket"`
}

func (l *Local) RemoveGroupTicket(ctx context.Context, req RemoveGroupTicketRequest) (RemoveGroupTicketResponse, error) {
	tid, err := l.store.ResolveTicketKey(ctx, req.Ticket)
	if err != nil {
		return RemoveGroupTicketResponse{}, Invalid(err)
	}
	if err := l.store.RemoveTicketFromGroup(ctx, tid, req.Actor); err != nil {
		return RemoveGroupTicketResponse{}, Invalid(err)
	}
	return RemoveGroupTicketResponse{Ticket: work.TicketKey(tid)}, nil
}

var _ GroupOps = (*Local)(nil)
