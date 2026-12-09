import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";

const source = readFileSync(
  new URL("../app/chores/page.tsx", import.meta.url),
  "utf8",
);

test("the Chores page reads the canonical chore-contract API", () => {
  assert.match(source, /getChores\(\)/);
  assert.match(source, /bitwing chore add/);
  assert.doesNotMatch(source, /api\/work\/chores[^-]/);
});

test("the Chores page links each definition to its own page", () => {
  assert.match(
    source,
    /href=\{`\/chores\/\$\{encodeURIComponent\(chore\.name\)\}`\}/,
  );
});

test("the Chores page carries the toggle control", () => {
  assert.match(source, /ChoreToggleButton/);
});

test("the Chores page renders delivered outcome receipts", () => {
  assert.match(source, /getChoreOutcomes/);
  assert.match(source, /Recent outcomes/);
  assert.match(source, /receipt\.delivered_at/);
  assert.doesNotMatch(source, /chore-runs\/.*\/outcome/);
});

// Every outcome row carries a whole stored envelope, so an unbounded query
// decodes history the page then throws away.
test("the Chores page bounds the outcome history it asks for", () => {
  assert.match(source, /getChoreOutcomes\(\{\s*limit:/);
  assert.doesNotMatch(source, /outcomes\.slice/);
  // run_id is the deliveries table's primary key; an executor-chosen
  // idempotency key can repeat across runs.
  assert.match(source, /key=\{o\.receipt\.run_id\}/);
});

test("chore detail pages fetch summaries and leave full run reads to explicit links", () => {
  const history = readFileSync(
    new URL("../app/chores/[name]/page.tsx", import.meta.url),
    "utf8",
  );
  const detail = readFileSync(
    new URL("../app/chores/[name]/runs/[id]/page.tsx", import.meta.url),
    "utf8",
  );
  assert.match(
    history,
    /getChoreRunPage\(name, search.page, search.snapshot\)/,
  );
  assert.doesNotMatch(history, /getChoreRuns\(|getChoreOutcomes\(|run.report/);
  assert.match(history, /prefetch=\{false\}/);
  assert.match(history, /snapshot: String\(history.snapshot\)/);
  assert.match(detail, /getChoreRun\(number\)/);
  assert.match(detail, /getChoreOutcomes\(\{ run: number \}\)/);
  assert.match(detail, /run.reason/);
});
