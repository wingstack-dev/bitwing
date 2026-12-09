import assert from "node:assert/strict";
import test from "node:test";

import type { Finding } from "./api.ts";
import {
  findingFacetValues,
  findingKind,
  findingMatchesSearch,
  findingSource,
  findingTicketFacetOptions,
  normalizeFindingFacetToken,
  normalizeFindingFacetTokens,
  reconcileFindingHead,
} from "./findings.ts";

function finding(overrides: Partial<Finding> = {}): Finding {
  return {
    id: 1,
    fingerprint: "manual:friction:abc",
    source: "manual",
    kind: "check",
    severity: "medium",
    title: "unclear handoff",
    status: "open",
    streak: 1,
    breaches: 1,
    first_seen: "2026-09-01T00:00:00Z",
    last_seen: "2026-09-01T00:00:00Z",
    ...overrides,
  };
}

test("friction is a finding kind", () => {
  const row = finding({ kind: "friction", labels: ["process", "retro"] });

  assert.equal(findingKind(row), "friction");
  assert.deepEqual(findingFacetValues(row, "kind"), ["friction"]);
  assert.deepEqual(findingFacetValues(row, "label"), ["process", "retro"]);
});

test("check findings carry an explicit kind", () => {
  assert.equal(findingKind(finding()), "check");
});

test("real sources remain filterable", () => {
  const row = finding({ kind: "security", source: "session-review" });

  assert.equal(findingSource(row), "session-review");
  assert.deepEqual(findingFacetValues(row, "source"), ["session-review"]);
});

test("entry ticket is a finding facet", () => {
  const row = finding({ linked_ticket: "BW-12", ticket: "BW-99" });
  assert.deepEqual(findingFacetValues(row, "ticket"), ["BW-12"]);
});

test("ticket facet offers a bounded set from visible findings", () => {
  const rows = [
    finding({ id: 1, linked_ticket: "BW-12" }),
    finding({ id: 2, linked_ticket: "bw-2" }),
    finding({ id: 3, linked_ticket: "BW-12" }),
  ];
  assert.deepEqual(findingTicketFacetOptions(rows, ["-BW-99"]), [
    "bw-99",
    "bw-2",
    "bw-12",
  ]);
  assert.deepEqual(findingTicketFacetOptions(rows, ["-BW-99"], 2), [
    "bw-99",
    "bw-2",
  ]);
});

test("finding facet token identity is case-insensitive", () => {
  assert.equal(normalizeFindingFacetToken("Security-Review"), "security-review");
  assert.equal(normalizeFindingFacetToken("-MixedRepo"), "-mixedrepo");
  assert.equal(normalizeFindingFacetToken("  friction "), "friction");
  assert.deepEqual(normalizeFindingFacetTokens("  , Security-Review "), [
    "security-review",
  ]);
});

test("a refreshed head preserves only the loaded tail after its boundary", () => {
  const current = {
    rows: Array.from({ length: 400 }, (_, index) =>
      finding({ id: 400 - index }),
    ),
    hasMore: true,
  };
  const refreshed = {
    rows: Array.from({ length: 200 }, (_, index) =>
      finding({ id: 401 - index, title: index === 1 ? "updated" : "same" }),
    ),
    hasMore: true,
  };

  const reconciled = reconcileFindingHead(current, refreshed);
  assert.equal(reconciled.rows.length, 401);
  assert.equal(reconciled.rows[0].id, 401);
  assert.equal(reconciled.rows[1].title, "updated");
  assert.equal(reconciled.rows.at(-1)?.id, 1);
  assert.equal(new Set(reconciled.rows.map(({ id }) => id)).size, 401);
  assert.equal(reconciled.hasMore, true);
});

test("a refreshed head drops rows removed inside the authoritative head", () => {
  const current = {
    rows: Array.from({ length: 300 }, (_, index) =>
      finding({ id: 300 - index }),
    ),
    hasMore: false,
  };
  const refreshedRows = current.rows
    .filter(({ id }) => id !== 250)
    .slice(0, 200);
  const reconciled = reconcileFindingHead(current, {
    rows: refreshedRows,
    hasMore: true,
  });

  assert.equal(reconciled.rows.some(({ id }) => id === 250), false);
  assert.equal(reconciled.rows.at(-1)?.id, 1);
  assert.equal(reconciled.hasMore, false);
});

test("an exhausted refreshed head replaces all loaded history", () => {
  const reconciled = reconcileFindingHead(
    {
      rows: Array.from({ length: 250 }, (_, index) =>
        finding({ id: 250 - index }),
      ),
      hasMore: true,
    },
    { rows: [finding({ id: 2 }), finding({ id: 1 })], hasMore: false },
  );
  assert.deepEqual(reconciled.rows.map(({ id }) => id), [2, 1]);
  assert.equal(reconciled.hasMore, false);
});

test("finding search includes kind, labels, and source", () => {
  const row = finding({
    kind: "friction",
    source: "manual",
    labels: ["tooling"],
  });

  assert.equal(findingMatchesSearch(row, "friction tooling manual"), true);
});
