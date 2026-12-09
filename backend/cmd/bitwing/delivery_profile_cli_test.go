package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestDeliveryProfileCLI_PublishPinRunAndInspect(t *testing.T) {
	useTempWorkDB(t)
	profile := work.DeliveryProfileDefinition{
		Key:      "bitwing-cli",
		Selector: work.DeliveryProfileSelector{Repository: "bitwing", Labels: []string{"cli"}},
		Stages:   []work.DeliveryStageDefinition{{Key: "documentation", Required: true}},
	}
	raw, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "delivery-profile.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	mustRunCLI(t, deliveryProfileCmd(), "publish", "--file", path)

	created := mustRunCLI(t, ticketCmd(), "create", "-t", "delivery cli", "-r", "bitwing", "-l", "cli", "-o", "json")
	var ticket work.Ticket
	if err := json.Unmarshal([]byte(created), &ticket); err != nil {
		t.Fatal(err)
	}
	mustRunCLI(t, ticketCmd(), "contract", "pin", "-i", ticket.Key, "-o", "json")
	started := mustRunCLI(t, ticketCmd(), "stage", "start", "-i", ticket.Key, "--stage", "documentation", "--holder", "opaque-docs", "-o", "json")
	var run work.DeliveryStageRun
	if err := json.Unmarshal([]byte(started), &run); err != nil {
		t.Fatal(err)
	}
	mustRunCLI(t, ticketCmd(), "stage", "complete", "-i", ticket.Key, "--run", strconv.FormatInt(run.ID, 10), "--holder", run.Holder, "--outcome", "not_applicable", "--reason", "no public behavior", "-o", "json")

	shown := mustRunCLI(t, ticketCmd(), "contract", "show", "-i", ticket.Key, "-o", "json")
	var contract work.TicketDeliveryContract
	if err := json.Unmarshal([]byte(shown), &contract); err != nil {
		t.Fatal(err)
	}
	if len(contract.Missing) != 0 || len(contract.Pins) != 1 || len(contract.Runs) != 1 {
		t.Fatalf("contract = %+v", contract)
	}
	mustRunCLI(t, ticketCmd(), "contract", "opt-out", "-i", ticket.Key, "--repo", "bitwing", "--reason", "documentation-only experiment", "-o", "json")
	shown = mustRunCLI(t, ticketCmd(), "contract", "show", "-i", ticket.Key, "-o", "json")
	if err := json.Unmarshal([]byte(shown), &contract); err != nil {
		t.Fatal(err)
	}
	if len(contract.Pins) != 1 || len(contract.OptOuts) != 1 || contract.OptOuts[0].Reason != "documentation-only experiment" || len(contract.Obligations) != 0 {
		t.Fatalf("opted-out contract = %+v", contract)
	}
}

func TestDeliveryProfilePublishAndShowAcceptOutputFlag(t *testing.T) {
	useTempWorkDB(t)
	profile := work.DeliveryProfileDefinition{
		Key:      "output-profile",
		Selector: work.DeliveryProfileSelector{Repository: "bitwing"},
		Stages:   []work.DeliveryStageDefinition{{Key: "documentation", Required: true}},
	}
	raw, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "delivery-profile.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	if out := mustRunCLI(t, deliveryProfileCmd(), "publish", "--file", path, "-o", "plain"); strings.TrimSpace(out) != "output-profile@1" {
		t.Errorf("publish plain output = %q, want output-profile@1", out)
	}
	if out := mustRunCLI(t, deliveryProfileCmd(), "show", "--key", "output-profile", "-o", "plain"); strings.TrimSpace(out) != "output-profile@1" {
		t.Errorf("show plain output = %q, want output-profile@1", out)
	}

	var shown work.DeliveryProfileDefinition
	out := mustRunCLI(t, deliveryProfileCmd(), "show", "--key", "output-profile", "-o", "json")
	if err := json.Unmarshal([]byte(out), &shown); err != nil {
		t.Fatalf("show output is not JSON: %v\n%s", err, out)
	}
	if shown.Key != "output-profile" || shown.Version != 1 {
		t.Errorf("shown = %s@%d, want output-profile@1", shown.Key, shown.Version)
	}
}
