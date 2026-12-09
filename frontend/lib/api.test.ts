import assert from "node:assert/strict";
import { test } from "node:test";
import {
  ackableCount,
  extLinks,
  orderedReportSections,
  type NeedsHumanInbox,
} from "./api.ts";

test("extension links only make web URLs navigable", () => {
  assert.deepEqual(
    extLinks({
      run: { url: "https://example.com/runs/1", label: "run 1" },
      script: { url: "javascript:alert(1)", label: "unsafe" },
      data: { url: "data:text/html,unsafe", label: "unsafe" },
      relative: { url: "/runs/2", label: "relative" },
    }),
    [{ namespace: "run", url: "https://example.com/runs/1", label: "run 1" }],
  );
});

test("closing-report sections render canonically ordered, blanks dropped, extras last", () => {
  assert.deepEqual(
    orderedReportSections({
      Manual: "clicked through",
      Summary: "shipped it",
      Zeta: "extra",
      Done: "the thing",
      "Not done": "  ",
      Alpha: "extra too",
    }),
    [
      ["Summary", "shipped it"],
      ["Done", "the thing"],
      ["Manual", "clicked through"],
      ["Alpha", "extra too"],
      ["Zeta", "extra"],
    ],
  );
});

test("acknowledge-all counts only ack rows that name a ticket", () => {
  const inbox: NeedsHumanInbox = {
    items: [
      { kind: "ack", ticket: "BW-1", since: "", action: "" },
      { kind: "ack", ticket: "BW-2", since: "", action: "" },
      { kind: "ack", chore: "nightly", since: "", action: "" },
      { kind: "decision", ticket: "BW-3", since: "", action: "" },
    ],
  };
  assert.equal(ackableCount(inbox), 2);
});
