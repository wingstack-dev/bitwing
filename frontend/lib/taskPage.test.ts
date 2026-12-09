import assert from "node:assert/strict";
import test from "node:test";
import { readFileSync } from "node:fs";
import { TASK_PAGE_SIZE, taskDayStart } from "./taskPage.ts";
import { ticketPageQuery } from "./api.ts";

test("ticket pages forward every filter and continuation without UI-only params", () => {
  const params = new URLSearchParams(
    "q=body+-absent&status=ready,-done&repo=one,two&label=-skip&created=today&updated=7d&day_start=2026-09-09T06%3A00%3A00Z&groupby=1&closed=1&page=3&limit=8&snapshot=125&overdue=1&escalated=1&display=cards",
  );
  const result = new URLSearchParams(ticketPageQuery(params).slice(1));
  params.delete("display");
  assert.deepEqual([...result].sort(), [...params].sort());
  assert.equal(ticketPageQuery(new URLSearchParams()), "");
});

test("today cutoff represents local midnight", () => {
  const now = new Date("2026-09-09T12:00:00Z");
  const expected = new Date(now);
  expected.setHours(0, 0, 0, 0);
  assert.equal(taskDayStart(now), expected.toISOString());
});

test("tasks use the bounded API result directly and retain navigation snapshot", () => {
  const page = readFileSync(
    new URL("../app/tasks/page.tsx", import.meta.url),
    "utf8",
  );
  const view = readFileSync(
    new URL("../components/TasksView.tsx", import.meta.url),
    "utf8",
  );
  assert.ok(page.includes("getTicketPage(params)"));
  assert.ok(!page.includes("selectTaskPage") && !page.includes("getTickets("));
  assert.ok(view.includes('params.set("snapshot", String(listing.snapshot))'));
  assert.ok(view.includes('p.delete("snapshot")'));
  const doc = readFileSync(
    new URL("../../backend/internal/docs/pages/working.md", import.meta.url),
    "utf8",
  );
  assert.ok(doc.includes(`shows ${TASK_PAGE_SIZE} matching tickets per page`));
});
