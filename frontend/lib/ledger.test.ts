import { test } from "node:test";
import assert from "node:assert/strict";
import { describeHold } from "./ledger.ts";

test("held here names the serving machine", () => {
  const d = describeHold({ host: "desktop", state: "held", holder: "desktop", released: false, held_here: true });
  assert.equal(d.label, "ledger held by desktop");
  assert.equal(d.tone, "done");
});

test("held elsewhere warns", () => {
  const d = describeHold({ host: "laptop", state: "held", holder: "desktop", released: false, held_here: false });
  assert.equal(d.label, "ledger held by desktop");
  assert.equal(d.tone, "blocked");
});

test("released and unmarked read as open", () => {
  assert.equal(describeHold({ host: "desktop", state: "released", holder: "desktop", released: true, held_here: false }).label, "ledger released by desktop");
  assert.equal(describeHold({ host: "desktop", state: "unmarked", released: true, held_here: false }).label, "ledger on desktop, unclaimed");
});
