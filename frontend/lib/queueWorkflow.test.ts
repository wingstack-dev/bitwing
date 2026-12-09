import assert from "node:assert/strict";
import test from "node:test";
import { groupQueueTickets } from "./queueWorkflow.ts";
import { type QueueTicket } from "./api.ts";

function ticket(overrides: Partial<QueueTicket>): QueueTicket {
  return {
    id: "BW-1",
    title: "work",
    status: "in_flight",
    workflow_key: "ticket",
    workflow_version: 1,
    priority: "P1",
    created_at: "2026-08-01T00:00:00Z",
    updated_at: "2026-08-01T00:00:00Z",
    ...overrides,
  };
}

test("now group derives from workflow metadata", () => {
  const metadataNow = ticket({
    id: "BW-1",
    status: "verifying",
    workflow_key: "delivery",
    workflow_version: 3,
    workflow_state: "verifying",
    workflow_metadata: {
      name: "verifying",
      label: "Verification",
      order: 30,
      queue: "now",
      turn: "agent",
    },
  });
  const defaultInFlight = ticket({
    id: "BW-2",
    status: "in_flight",
    workflow_metadata: {
      name: "in_flight", label: "In flight", order: 30, queue: "now", turn: "agent",
    },
  });
  const defaultReady = ticket({
    id: "BW-3",
    status: "ready",
    rank: 1,
    workflow_metadata: {
      name: "ready", label: "Ready", order: 20, queue: "next", turn: "agent",
    },
  });

  const groups = groupQueueTickets([metadataNow, defaultInFlight, defaultReady]);
  assert.deepEqual(
    groups.now.map((item) => item.id),
    ["BW-1", "BW-2"],
  );
  assert.deepEqual(
    groups.upNext.map((item) => item.id),
    ["BW-3"],
  );
});

test("custom metadata-next states never enter default triage/defer groups", () => {
  const ranked = ticket({
    id: "BW-10",
    status: "ready",
    workflow_key: "ticket",
    rank: 1,
    workflow_metadata: {
      name: "ready", label: "Ready", order: 20, queue: "next", turn: "agent",
    },
  });
  const untriaged = ticket({
    id: "BW-11",
    status: "triage",
    workflow_key: "ticket",
    workflow_metadata: {
      name: "triage", label: "Triage", order: 10, queue: "next", turn: "owner",
    },
  });
  const deferred = ticket({
    id: "BW-12",
    status: "triage",
    workflow_key: "ticket",
    defer_reason: "later",
    workflow_metadata: {
      name: "triage", label: "Triage", order: 10, queue: "next", turn: "owner",
    },
  });
  const custom = ticket({
    id: "BW-13",
    status: "awaiting_sources",
    workflow_key: "research",
    workflow_version: 1,
    workflow_state: "awaiting_sources",
    workflow_metadata: {
      name: "awaiting_sources",
      label: "Awaiting sources",
      order: 20,
      queue: "next",
      turn: "agent",
    },
  });

  const groups = groupQueueTickets([ranked, untriaged, deferred, custom]);
  assert.deepEqual(
    groups.upNext.map((item) => item.id),
    ["BW-10", "BW-13"],
  );
  assert.deepEqual(
    groups.untriaged.map((item) => item.id),
    ["BW-11"],
  );
  assert.deepEqual(
    groups.deferred.map((item) => item.id),
    ["BW-12"],
  );
  assert.equal(groups.triagedCount, 2);
  assert.equal(groups.defaultNext.length, 3);
});
