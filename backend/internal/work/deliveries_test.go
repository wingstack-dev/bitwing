package work

import (
	"context"
	"testing"
)

func newDeliveryTicket(t *testing.T, s *Store) int64 {
	t.Helper()
	ticket, err := s.CreateTicket(context.Background(), Ticket{Title: "spans two repos", Repo: "bitwing"})
	if err != nil {
		t.Fatalf("create ticket: %v", err)
	}
	return ticket.ID
}

func TestDeliveryDeclarationLifecycle(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tid := newDeliveryTicket(t, s)

	first, err := s.DeclareDelivery(ctx, tid, "sample-docs", "fable", "the standards card")
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.DeclareDelivery(ctx, tid, "sample-docs", "fable", "ignored replacement")
	if err != nil || again.ID != first.ID || again.Note != first.Note || again.Status != DeliveryPending {
		t.Fatalf("idempotent declaration = %+v, err=%v", again, err)
	}
	withdrawn, err := s.WithdrawDelivery(ctx, tid, "sample-docs", "committed directly")
	if err != nil || withdrawn.Status != DeliveryWithdrawn || withdrawn.WithdrawnReason != "committed directly" {
		t.Fatalf("withdrawn = %+v, err=%v", withdrawn, err)
	}
	rearmed, err := s.DeclareDelivery(ctx, tid, "sample-docs", "fable", "")
	if err != nil || rearmed.Status != DeliveryPending || rearmed.WithdrawnReason != "" || rearmed.Note != first.Note {
		t.Fatalf("redeclared = %+v, err=%v", rearmed, err)
	}
	all, err := s.ListDeliveries(ctx, tid)
	if err != nil || len(all) != 1 {
		t.Fatalf("deliveries = %+v, err=%v", all, err)
	}
}

func TestDeliveryValidation(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tid := newDeliveryTicket(t, s)
	if _, err := s.DeclareDelivery(ctx, tid, "  ", "fable", ""); err == nil {
		t.Fatal("blank repository was accepted")
	}
	if _, err := s.DeclareDelivery(ctx, 9999, "sample-docs", "fable", ""); err == nil {
		t.Fatal("missing ticket was accepted")
	}
	if _, err := s.WithdrawDelivery(ctx, tid, "sample-docs", "nothing owed"); err == nil {
		t.Fatal("undeclared delivery was withdrawn")
	}
	if _, err := s.DeclareDelivery(ctx, tid, "sample-docs", "fable", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WithdrawDelivery(ctx, tid, "sample-docs", "  "); err == nil {
		t.Fatal("blank withdrawal reason was accepted")
	}
}
