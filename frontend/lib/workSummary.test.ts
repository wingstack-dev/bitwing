import assert from "node:assert/strict";
import test from "node:test";
import { homeOpenCount } from "./workSummary.ts";

test("home uses server terminal semantics for custom done and cancelled names", () => {
  const summary = {
    open: 2,
    counts: { done: 1, cancelled: 1, released: 1 },
  };
  assert.equal(homeOpenCount(summary), 2);
});
