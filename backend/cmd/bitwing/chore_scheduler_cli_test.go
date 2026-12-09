package main

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestChoreSchedulerRunAndStatusJSON(t *testing.T) {
	useTempWorkDB(t)
	t.Setenv("BITWING_HOLDER", "test-scheduler")
	mustRunCLI(t, choreCmd(), "add",
		"--name", "architecture", "--executor", "script", "--every", "1h",
		"--message", "review recent changes", "--claim-timeout", "5m", "-o", "json")

	out := mustRunCLI(t, choreCmd(), "scheduler", "run",
		"--at", "2026-08-06T12:00:00Z", "-o", "json")
	var result work.ChoreSchedulerResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	if result.Claim == nil || result.Claim.Run.Chore != "architecture" || result.Claim.Run.Holder != "test-scheduler" {
		t.Fatalf("scheduler result = %+v", result)
	}

	out = mustRunCLI(t, choreCmd(), "scheduler", "status", "--at", "2026-08-06T12:01:00Z", "-o", "json")
	status := decodeNDJSON[work.ChoreSchedulerStatus](t, out)
	if len(status) != 1 || status[0].State != work.ChoreSchedulerHealthy || status[0].RunID != result.Claim.Run.ID {
		t.Fatalf("scheduler status = %+v", status)
	}
}

func TestChoreSchedulerFailCLIReleasesAttemptForLaterRetry(t *testing.T) {
	useTempWorkDB(t)
	t.Setenv("BITWING_HOLDER", "one-pass")
	mustRunCLI(t, choreCmd(), "add",
		"--name", "one-pass", "--executor", "script", "--every", "1h",
		"--message", "inspect", "--claim-timeout", "5m", "--retry-attempts", "2",
		"--retry-backoff", "10m", "-o", "json")
	claimedJSON := mustRunCLI(t, choreCmd(), "scheduler", "run",
		"--at", "2026-08-06T12:00:00Z", "-o", "json")
	var claimed work.ChoreSchedulerResult
	if err := json.Unmarshal([]byte(claimedJSON), &claimed); err != nil || claimed.Claim == nil {
		t.Fatalf("claim = %+v, %v", claimed, err)
	}
	failureJSON := mustRunCLI(t, choreCmd(), "scheduler", "fail",
		"--run", fmt.Sprint(claimed.Claim.Run.ID), "--reason", "provider unavailable",
		"--at", "2026-08-06T12:01:00Z", "-o", "json")
	var failure work.ChoreSchedulerRecovery
	if err := json.Unmarshal([]byte(failureJSON), &failure); err != nil || failure.RetryAfter == nil ||
		failure.RetryAfter.Format(time.RFC3339) != "2026-08-06T12:11:00Z" {
		t.Fatalf("failure = %+v, %v", failure, err)
	}
	retryJSON := mustRunCLI(t, choreCmd(), "scheduler", "run",
		"--at", "2026-08-06T12:11:00Z", "-o", "json")
	var retry work.ChoreSchedulerResult
	if err := json.Unmarshal([]byte(retryJSON), &retry); err != nil || retry.Claim == nil || retry.Claim.Attempt != 2 {
		t.Fatalf("retry = %+v, %v", retry, err)
	}
}

func TestChoreSchedulerEventCLIReplaysDelivery(t *testing.T) {
	useTempWorkDB(t)
	t.Setenv("BITWING_HOLDER", "test-hook")
	mustRunCLI(t, choreCmd(), "add",
		"--name", "sentry", "--executor", "codex", "--event", "sentry.issue",
		"--message", "inspect issue", "-o", "json")
	first := mustRunCLI(t, choreCmd(), "scheduler", "event",
		"--event", "sentry.issue", "--key", "delivery-1", "-o", "json")
	repeat := mustRunCLI(t, choreCmd(), "scheduler", "event",
		"--event", "sentry.issue", "--key", "delivery-1", "-o", "json")
	var one, two work.ChoreSchedulerResult
	if err := json.Unmarshal([]byte(first), &one); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(repeat), &two); err != nil {
		t.Fatal(err)
	}
	if one.Claim == nil || two.Claim == nil || one.Claim.Run.ID != two.Claim.Run.ID || !two.Idempotent {
		t.Fatalf("first = %+v, repeat = %+v", one, two)
	}
}
