import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";

const page = readFileSync(
  new URL("../app/findings/page.tsx", import.meta.url),
  "utf8",
);
const view = readFileSync(
  new URL("../components/FindingsView.tsx", import.meta.url),
  "utf8",
);

test("the Findings page bounds its initial API payload", () => {
  assert.match(page, /limit: FINDING_PAGE_SIZE \+ 1/);
  assert.match(page, /getFindingFacets\(\)/);
  assert.match(page, /batch\.slice\(0, FINDING_PAGE_SIZE\)/);
  assert.doesNotMatch(page, /all:\s*true/);
});

test("the Findings view loads later server pages with the active filters", () => {
  assert.match(view, /filter\.afterSeverity = cursor\.severity/);
  assert.match(view, /filter\.afterID = cursor\.id/);
  assert.match(view, /getFindings\(filter\)/);
  assert.match(view, /activeFilterKey\.current !== launchKey/);
  assert.match(view, /finally \{\s*setLoadingMore\(false\)/);
  assert.match(view, /Could not load more findings/);
  assert.match(view, /Load more findings/);
});

test("live refresh preserves an expanded findings history", () => {
  assert.match(view, /filterKey !== previousFilterKey\.current/);
  assert.match(view, /reconcileFindingHead\(current, refreshed\)/);
  assert.doesNotMatch(view, /visibleLimit|loadFindingWindow/);
});
