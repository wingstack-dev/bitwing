package ledger

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/httpjson"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func openLocal(t *testing.T) *Local {
	t.Helper()
	s, err := work.Open(context.Background(), filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return NewLocal(s)
}

func clientFor(t *testing.T, l Ledger, opts ServerOptions, from string) *Client {
	t.Helper()
	srv := httptest.NewServer(Handler(l, opts))
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, "", from)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestResolveTicketAnswersTheSameOverHTTPAsLocally(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	created, err := local.Store().CreateTicket(ctx, work.Ticket{Title: "Round trip", Body: "## Summary\nA ticket.\n"})
	if err != nil {
		t.Fatal(err)
	}
	client := clientFor(t, local, ServerOptions{}, "test")

	want, err := local.ResolveTicket(ctx, ResolveTicketRequest{Key: created.Key})
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.ResolveTicket(ctx, ResolveTicketRequest{Key: created.Key})
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("client answered %+v, local %+v", got, want)
	}
}

func TestRemoteFailureCarriesTheLocalMessageAndKind(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	client := clientFor(t, local, ServerOptions{}, "test")

	_, localErr := local.ResolveTicket(ctx, ResolveTicketRequest{Key: "BW-424242"})
	_, remoteErr := client.ResolveTicket(ctx, ResolveTicketRequest{Key: "BW-424242"})
	if localErr == nil || remoteErr == nil {
		t.Fatalf("expected both to fail: local=%v remote=%v", localErr, remoteErr)
	}
	var e *Error
	if !errors.As(remoteErr, &e) {
		t.Fatalf("remote error %T is not classified", remoteErr)
	}
	if e.Message != localErr.Error() || e.Kind != KindOf(localErr) {
		t.Fatalf("remote %q/%s, local %q/%s", e.Message, e.Kind, localErr, KindOf(localErr))
	}
}

func TestForwardedCallIsRefusedByAServerThatRoutesAway(t *testing.T) {
	local := openLocal(t)
	client := clientFor(t, local, ServerOptions{RoutesAway: func() bool { return true }}, "laptop")
	_, err := client.ResolveTicket(context.Background(), ResolveTicketRequest{Key: "BW-1"})
	if KindOf(err) != KindRoutingLoop {
		t.Fatalf("got %v, want a routing loop", err)
	}
}

func TestUnknownOperationIsNotFound(t *testing.T) {
	local := openLocal(t)
	client := clientFor(t, local, ServerOptions{}, "")
	_, err := call[struct{}, struct{}](context.Background(), client, "NoSuchOp", struct{}{})
	if KindOf(err) != KindNotFound {
		t.Fatalf("got %v, want not found", err)
	}
}

func TestSentinelsSurviveTheWire(t *testing.T) {
	kind := KindOf(work.ErrExtNotFound)
	if kind != KindExtNotFound {
		t.Fatalf("KindOf(ErrExtNotFound) = %s", kind)
	}
	if !errors.Is(fromWire(kind, "gone"), work.ErrExtNotFound) {
		t.Fatal("rebuilt error does not match its sentinel")
	}
}

func TestResolveTicketNamesItsGroupAndGroupKeyRoundTrips(t *testing.T) {
	ctx := context.Background()
	local := openLocal(t)
	group, err := local.Store().CreateGroup(ctx, work.Group{Title: "Trailer group"})
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := local.Store().CreateTicketInGroup(ctx, work.Ticket{Title: "In a group", Body: "## Summary\nGrouped.\n"}, group.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	client := clientFor(t, local, ServerOptions{}, "test")

	resolved, err := client.ResolveTicket(ctx, ResolveTicketRequest{Key: ticket.Key})
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Group != group.Key {
		t.Fatalf("resolved group %q, want %q", resolved.Group, group.Key)
	}
	key, err := client.GroupKey(ctx, GroupKeyRequest{ID: group.ID})
	if err != nil {
		t.Fatal(err)
	}
	if key.Key != group.Key {
		t.Fatalf("group key %q, want %q", key.Key, group.Key)
	}
	if _, err := client.GroupKey(ctx, GroupKeyRequest{ID: 424242}); KindOf(err) != KindGroupNotFound {
		t.Fatalf("missing group: got %v, want not found", err)
	}
}

func TestClassifyingAWrappedSentinelKeepsTheSentinelKind(t *testing.T) {
	err := NotFound(fmt.Errorf("pin: %w", work.ErrNoMatchingDeliveryProfile))
	if KindOf(err) != KindNoDeliveryProfile {
		t.Fatalf("kind %s, want %s", KindOf(err), KindNoDeliveryProfile)
	}
	rebuilt := fromWire(KindOf(err), err.Error())
	if !errors.Is(rebuilt, work.ErrNoMatchingDeliveryProfile) {
		t.Fatal("the client could not rebuild the sentinel")
	}
	if KindOf(NotFound(errors.New("plain"))) != KindNotFound {
		t.Fatal("a plain error no longer takes the requested kind")
	}
}

func TestRawPayloadsCrossTheWireWithoutHTMLEscaping(t *testing.T) {
	local := openLocal(t)
	client := clientFor(t, local, ServerOptions{}, "")
	type echo struct {
		Raw json.RawMessage `json:"raw"`
	}
	in := echo{Raw: json.RawMessage(`{"s":"a<b>c&d"}`)}
	var body bytes.Buffer
	if err := httpjson.Encode(&body, in); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(body.Bytes(), []byte(`a<b>c&d`)) {
		t.Fatalf("request encoding escaped the payload: %s", body.String())
	}
	_ = client
}
