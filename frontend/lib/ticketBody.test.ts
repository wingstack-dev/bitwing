import assert from "node:assert/strict";
import test from "node:test";
import { BODY_SCAFFOLD, ticketCreateBody } from "./ticketBody.ts";

test("an untouched ticket template submits an empty body", () => {
  assert.equal(ticketCreateBody(BODY_SCAFFOLD), "");
  assert.equal(ticketCreateBody(`  ${BODY_SCAFFOLD}  `), "");
});

test("edited ticket bodies remain available for server validation", () => {
  for (const body of ["", "  ", "unfinished", BODY_SCAFFOLD.replace("<the scope: what will change>", "Fix the form")]) {
    assert.equal(ticketCreateBody(body), body.trim());
  }
});
