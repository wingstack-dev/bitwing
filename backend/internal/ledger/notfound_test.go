package ledger

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// A missing record is one answer whatever verb asked for it, so a caller can
// branch on the sentinel instead of on the verb it happened to call.
func TestMissingTicketIsNotFoundWhicheverVerbAsked(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	missing := "BW-404"

	for name, call := range map[string]func() error{
		"show": func() error {
			_, err := local.ShowTicket(ctx, ShowTicketRequest{Ticket: missing})
			return err
		},
		"status": func() error {
			_, err := local.SetTicketStatus(ctx, SetTicketStatusRequest{Key: missing, Status: work.StatusReady})
			return err
		},
		"edit": func() error {
			title := "renamed"
			_, err := local.EditTicket(ctx, EditTicketRequest{Ticket: missing, Update: work.TicketUpdate{Title: &title}})
			return err
		},
		"comment": func() error {
			_, err := local.CommentTicket(ctx, CommentTicketRequest{Ticket: missing, Body: "note"})
			return err
		},
		"group add": func() error {
			group, err := local.Store().CreateGroup(ctx, work.Group{Title: "holder"})
			if err != nil {
				t.Fatal(err)
			}
			_, err = local.AddGroupTickets(ctx, AddGroupTicketsRequest{Group: group.Key, Tickets: []string{missing}})
			return err
		},
	} {
		err := call()
		if !errors.Is(err, work.ErrTicketNotFound) {
			t.Errorf("%s: error %v does not match work.ErrTicketNotFound", name, err)
		}
		if got := KindOf(err); got != KindTicketNotFound {
			t.Errorf("%s: kind = %q, want %q", name, got, KindTicketNotFound)
		}
		if got := statusOf(KindOf(err)); got != http.StatusNotFound {
			t.Errorf("%s: status = %d, want %d", name, got, http.StatusNotFound)
		}
	}
}

func TestMissingGroupIsNotFoundWhicheverVerbAsked(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	missing := "G-404"

	for name, call := range map[string]func() error{
		"show": func() error {
			_, err := local.ShowGroup(ctx, ShowGroupRequest{Group: missing})
			return err
		},
		"tree": func() error {
			_, err := local.ListGroups(ctx, ListGroupsRequest{Group: missing})
			return err
		},
		"edit": func() error {
			title := "renamed"
			_, err := local.EditGroup(ctx, EditGroupRequest{Group: missing, Title: &title})
			return err
		},
		"status": func() error {
			_, err := local.SetGroupStatus(ctx, SetGroupStatusRequest{Group: missing, Status: work.GroupDone})
			return err
		},
		"create child": func() error {
			_, err := local.CreateGroup(ctx, CreateGroupRequest{Title: "child", Parent: missing})
			return err
		},
	} {
		err := call()
		if !errors.Is(err, work.ErrGroupNotFound) {
			t.Errorf("%s: error %v does not match work.ErrGroupNotFound", name, err)
		}
		if got := KindOf(err); got != KindGroupNotFound {
			t.Errorf("%s: kind = %q, want %q", name, got, KindGroupNotFound)
		}
		if got := statusOf(KindOf(err)); got != http.StatusNotFound {
			t.Errorf("%s: status = %d, want %d", name, got, http.StatusNotFound)
		}
	}
}

// The client rebuilds the sentinel from the kind, so errors.Is answers the same
// on both sides of the wire.
func TestMissingRecordsSurviveTheWire(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	client := clientFor(t, local, ServerOptions{}, "test")

	_, err := client.ShowTicket(ctx, ShowTicketRequest{Ticket: "BW-404"})
	if !errors.Is(err, work.ErrTicketNotFound) {
		t.Errorf("remote ticket error %v does not match work.ErrTicketNotFound", err)
	}
	_, err = client.ShowGroup(ctx, ShowGroupRequest{Group: "G-404"})
	if !errors.Is(err, work.ErrGroupNotFound) {
		t.Errorf("remote group error %v does not match work.ErrGroupNotFound", err)
	}
}

// The two sentinels read the same because each is the tail of the message that
// wraps it, so their separation rests on identity alone.
func TestTheTwoNotFoundSentinelsDoNotCrossMatch(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)

	_, ticketErr := local.ShowTicket(ctx, ShowTicketRequest{Ticket: "BW-404"})
	if errors.Is(ticketErr, work.ErrGroupNotFound) {
		t.Errorf("a missing ticket matched work.ErrGroupNotFound: %v", ticketErr)
	}
	_, groupErr := local.ShowGroup(ctx, ShowGroupRequest{Group: "G-404"})
	if errors.Is(groupErr, work.ErrTicketNotFound) {
		t.Errorf("a missing group matched work.ErrTicketNotFound: %v", groupErr)
	}
}
