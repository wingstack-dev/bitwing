import assert from "node:assert/strict";
import { test } from "node:test";
import { summarizeEntry } from "./brief.ts";
import type { ActivityEntry } from "./api.ts";

test("briefing lines describe activity messages and lifecycle events", () => {
  const cases: Array<[ActivityEntry, string]> = [
    [
      {
        source: "activity",
        kind: "fix",
        at: "2026-08-07T00:00:00Z",
        activity: {
          id: "A-1",
          message: "patched the gate",
          kind: "fix",
          created_at: "2026-08-07T00:00:00Z",
        },
      },
      "patched the gate",
    ],
    [
      {
        source: "event",
        kind: "group",
        at: "2026-08-07T00:00:00Z",
        ticket: "BW-9",
        event: {
          id: 1,
          ticket: "BW-9",
          kind: "group",
          from: "G-1",
          created_at: "2026-08-07T00:00:00Z",
        },
      },
      "BW-9 left group G-1",
    ],
  ];
  for (const [entry, want] of cases) {
    assert.equal(summarizeEntry(entry), want);
  }
});
