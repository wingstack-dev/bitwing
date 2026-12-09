package main

import (
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func listDeliveries(t *testing.T, key string) []work.Delivery {
	t.Helper()
	out := mustRunCLI(t, ticketCmd(), "delivery", "list", "-i", key, "-o", "json")
	deliveries := decodeNDJSON[work.Delivery](t, out)
	return deliveries
}

func TestDeliveryDeclareListAndDrop(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "owes the vault", "-r", "proj", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "delivery", "declare", "-i", "BW-1", "-r", "vault", "-m", "the design note", "-o", "plain")

	deliveries := listDeliveries(t, "BW-1")
	if len(deliveries) != 1 || deliveries[0].Status != work.DeliveryPending {
		t.Fatalf("deliveries after declaration = %+v, want one pending row", deliveries)
	}

	mustRunCLI(t, ticketCmd(), "delivery", "drop", "-i", "BW-1", "-r", "vault", "-m", "not needed", "-o", "plain")
	deliveries = listDeliveries(t, "BW-1")
	if len(deliveries) != 1 || deliveries[0].Status != work.DeliveryWithdrawn || deliveries[0].WithdrawnReason != "not needed" {
		t.Fatalf("deliveries after withdrawal = %+v, want one withdrawn row with reason", deliveries)
	}
}

func TestDeliveryListReportsWhatEachRepoIsOwed(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "owes two repos", "-r", "proj", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "delivery", "declare", "-i", "BW-1", "-r", "vault", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "delivery", "declare", "-i", "BW-1", "-r", "image-pipeline", "-o", "plain")

	deliveries := listDeliveries(t, "BW-1")
	if len(deliveries) != 2 {
		t.Fatalf("deliveries = %d, want both declarations: %+v", len(deliveries), deliveries)
	}
	for _, delivery := range deliveries {
		if delivery.Status != work.DeliveryPending {
			t.Errorf("%s status = %q, want pending", delivery.Repo, delivery.Status)
		}
	}
}
