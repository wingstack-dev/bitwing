package app

import (
	"context"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestDeliveryProfileAPIExposesPinsRunsAndContract(t *testing.T) {
	ts := newTestServer(t)
	profile := work.DeliveryProfileDefinition{
		Key:      "bitwing-api",
		Selector: work.DeliveryProfileSelector{Repository: "bitwing", Labels: []string{"api"}},
		Stages:   []work.DeliveryStageDefinition{{Key: "review", Required: true}},
	}
	var published work.DeliveryProfileDefinition
	if code := postJSON(t, ts.URL+"/api/work/delivery-profiles", profile, &published); code != 201 {
		t.Fatalf("publish profile status = %d", code)
	}
	var ticket work.Ticket
	if code := postJSON(t, ts.URL+"/api/work/tickets", map[string]any{"title": "delivery api", "repo": "bitwing", "labels": []string{"api"}}, &ticket); code != 201 {
		t.Fatalf("create ticket status = %d", code)
	}
	var pin work.DeliveryProfilePin
	if code := postJSON(t, ts.URL+"/api/work/tickets/"+ticket.Key+"/delivery-contract/pins", map[string]any{"repository": "bitwing"}, &pin); code != 200 {
		t.Fatalf("pin status = %d", code)
	}
	// safety: stage writes are CLI-only, so seed the run through the store the
	// way the CLI does, then read it over the kept routes.
	ctx := context.Background()
	seed, err := work.Open(ctx, work.DBPath())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	ticketID, err := seed.ResolveTicketKey(ctx, ticket.Key)
	if err != nil {
		t.Fatalf("resolve ticket key: %v", err)
	}
	run, err := seed.StartDeliveryStage(ctx, ticketID, "bitwing", "review", "opaque-reviewer", "abc", "")
	if err != nil {
		t.Fatalf("start stage: %v", err)
	}
	if _, err := seed.CompleteDeliveryStage(ctx, ticketID, run.ID, run.Holder, "waived", "low risk", nil, "", ""); err != nil {
		t.Fatalf("complete stage: %v", err)
	}
	_ = seed.Close()
	var runs []work.DeliveryStageRun
	if code := getJSON(t, ts.URL+"/api/work/tickets/"+ticket.Key+"/stages", &runs); code != 200 {
		t.Fatalf("list stages status = %d", code)
	}
	if len(runs) != 1 || runs[0].Outcome != work.StageOutcomeWaived {
		t.Fatalf("stage runs = %+v", runs)
	}
	var contract work.TicketDeliveryContract
	if code := getJSON(t, ts.URL+"/api/work/tickets/"+ticket.Key+"/delivery-contract", &contract); code != 200 {
		t.Fatalf("contract status = %d", code)
	}
	if len(contract.Missing) != 0 || len(contract.Runs) != 1 || contract.Runs[0].Outcome != work.StageOutcomeWaived {
		t.Fatalf("contract = %+v", contract)
	}
	var optOut work.DeliveryProfileOptOut
	if code := postJSON(t, ts.URL+"/api/work/tickets/"+ticket.Key+"/delivery-contract/opt-outs", map[string]any{"repository": "bitwing", "reason": "profile does not fit this work"}, &optOut); code != 200 {
		t.Fatalf("opt-out status = %d", code)
	}
	if optOut.Reason != "profile does not fit this work" || optOut.Actor == "" {
		t.Fatalf("opt-out = %+v", optOut)
	}
	if code := getJSON(t, ts.URL+"/api/work/tickets/"+ticket.Key+"/delivery-contract", &contract); code != 200 {
		t.Fatalf("opted-out contract status = %d", code)
	}
	if len(contract.Pins) != 1 || len(contract.OptOuts) != 1 || len(contract.Obligations) != 0 {
		t.Fatalf("opted-out contract = %+v", contract)
	}
}
