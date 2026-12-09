import assert from "node:assert/strict";
import test from "node:test";
import { ticketPageQuery } from "./api.ts";
import { groupFilterQuery, groupListProjection } from "./groupList.ts";
import { localSnoozeDate, snoozeDateISO, snoozeFilterValue } from "./snooze.ts";

test("snooze dates resolve to browser-local midnight across daylight saving time", () => {
  const previous = process.env.TZ;
  process.env.TZ = "America/Denver";
  try {
    assert.equal(snoozeDateISO("2026-09-30"), "2026-09-30T06:00:00.000Z");
    assert.equal(snoozeDateISO("2026-12-01"), "2026-12-01T07:00:00.000Z");
    assert.equal(localSnoozeDate("2026-09-30T06:00:00Z"), "2026-09-30");
    assert.equal(snoozeDateISO("2026-02-30"), null);
    assert.equal(snoozeDateISO("tomorrow"), null);
  } finally {
    if (previous === undefined) delete process.env.TZ;
    else process.env.TZ = previous;
  }
});

test("snooze visibility accepts only active, snoozed, and all", () => {
  assert.equal(snoozeFilterValue(null), "active");
  assert.equal(snoozeFilterValue("unexpected"), "active");
  assert.equal(snoozeFilterValue("snoozed"), "snoozed");
  assert.equal(snoozeFilterValue("all"), "all");
});

test("snooze filters reach ticket paging and persist in group URLs", () => {
  assert.equal(
    ticketPageQuery(new URLSearchParams("snooze=snoozed&page=2")),
    "?page=2&snooze=snoozed",
  );
  assert.equal(groupFilterQuery("snooze=all&unknown=ignored"), "snooze=all");
});
test("group ticket projection retains effective alarm dates and inheritance", () => {
  const result = groupListProjection([
    {
      id: "G-1",
      title: "Group",
      status: "triage",
      created_at: "",
      updated_at: "",
      tickets: [
        {
          id: "BW-1",
          title: "Ticket",
          priority: "P2",
          status: "triage",
          created_at: "",
          updated_at: "",
          effective_snoozed_until: "2099-09-30T06:00:00Z",
          snoozed_by_group: "G-1",
          body: "Keep bodies out of group lists",
        },
      ],
    },
  ]);
  assert.equal(
    result[0].tickets?.[0].effective_snoozed_until,
    "2099-09-30T06:00:00Z",
  );
  assert.equal(result[0].tickets?.[0].snoozed_by_group, "G-1");
  assert.equal("body" in result[0].tickets![0], false);
});
