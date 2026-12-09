import assert from "node:assert/strict";
import test from "node:test";
import {
  compareGroups,
  dateWindowLabel,
  dateWindowStart,
  extractFacetTokens,
  formatSortSpec,
  inDateWindow,
  matchesSearch,
  matchesSelection,
  parseSortSpec,
  splitSelection,
  toggleToken,
} from "./filters.ts";

test("splitSelection separates polarities", () => {
  assert.deepEqual(splitSelection(["ready", "-done", "-cancelled"]), {
    include: ["ready"],
    exclude: ["done", "cancelled"],
  });
});

test("splitSelection keeps a lone dash as an include", () => {
  assert.deepEqual(splitSelection(["-"]), { include: ["-"], exclude: [] });
});

test("toggleToken adds an include", () => {
  assert.deepEqual(toggleToken(["ready"], "done"), ["ready", "done"]);
});

test("toggleToken removes an existing include", () => {
  assert.deepEqual(toggleToken(["ready", "done"], "done"), ["ready"]);
});

test("toggleToken exclude replaces an include of the same value", () => {
  assert.deepEqual(toggleToken(["done"], "done", "exclude"), ["-done"]);
});

test("toggleToken include replaces an exclude of the same value", () => {
  assert.deepEqual(toggleToken(["-done"], "done", "include"), ["done"]);
});

test("toggleToken removes an existing exclude when toggled again", () => {
  assert.deepEqual(toggleToken(["-done"], "done", "exclude"), []);
});

test("matchesSelection passes everything on an empty selection", () => {
  assert.equal(matchesSelection(["done"], []), true);
});

test("matchesSelection requires an include hit", () => {
  assert.equal(matchesSelection(["ready"], ["done"]), false);
  assert.equal(matchesSelection(["done"], ["done"]), true);
});

test("matchesSelection rejects an exclude hit", () => {
  assert.equal(matchesSelection(["ui", "fleet"], ["-fleet"]), false);
  assert.equal(matchesSelection(["ui"], ["-fleet"]), true);
});

test("matchesSelection combines include and exclude", () => {
  assert.equal(matchesSelection(["ui", "fleet"], ["ui", "-fleet"]), false);
  assert.equal(matchesSelection(["ui"], ["ui", "-fleet"]), true);
});

test("matchesSelection compares facet values case-insensitively", () => {
  assert.equal(matchesSelection(["Security-Review"], ["security-review"]), true);
  assert.equal(matchesSelection(["MixedRepo"], ["-mixedrepo"]), false);
});

test("matchesSearch ANDs terms and honors negation", () => {
  assert.equal(matchesSearch("Fix the queue view", "queue fix"), true);
  assert.equal(matchesSearch("Fix the queue view", "queue -fix"), false);
  assert.equal(matchesSearch("Fix the queue view", "queue -missing"), true);
});

test("matchesSearch is case-insensitive and empty query passes", () => {
  assert.equal(matchesSearch("Alpha Beta", "ALPHA"), true);
  assert.equal(matchesSearch("Alpha Beta", ""), true);
});

test("extractFacetTokens pulls known facet tokens and leaves the rest", () => {
  const { rest, tokens } = extractFacetTokens(
    "flaky repo:bitwing -label:ui gate",
    ["repo", "label"],
  );
  assert.equal(rest, "flaky gate");
  assert.deepEqual(tokens, [
    { key: "repo", value: "bitwing", mode: "include" },
    { key: "label", value: "ui", mode: "exclude" },
  ]);
});

test("extractFacetTokens ignores unknown keys and empty values", () => {
  const { rest, tokens } = extractFacetTokens("owner:me repo:", ["repo"]);
  assert.equal(rest, "owner:me repo:");
  assert.deepEqual(tokens, []);
});

test("dateWindowStart computes local midnight for today", () => {
  const now = new Date(2026, 7, 7, 15, 30, 0);
  const start = dateWindowStart("today", now);
  assert.equal(start, new Date(2026, 7, 7, 0, 0, 0, 0).getTime());
});

test("dateWindowStart computes rolling windows and rejects unknowns", () => {
  const now = new Date(2026, 7, 7, 12, 0, 0);
  assert.equal(dateWindowStart("7d", now), now.getTime() - 7 * 86400000);
  assert.equal(dateWindowStart("30d", now), now.getTime() - 30 * 86400000);
  assert.equal(dateWindowStart("", now), null);
  assert.equal(dateWindowStart("90d", now), null);
});

test("inDateWindow filters timestamps against a window", () => {
  const now = new Date(2026, 7, 7, 12, 0, 0);
  const recent = new Date(2026, 7, 5).toISOString();
  const old = new Date(2026, 5, 1).toISOString();
  assert.equal(inDateWindow(recent, "7d", now), true);
  assert.equal(inDateWindow(old, "7d", now), false);
  assert.equal(inDateWindow(old, "", now), true);
  assert.equal(inDateWindow(undefined, "7d", now), false);
  assert.equal(inDateWindow("garbage", "7d", now), false);
});

test("dateWindowLabel names known windows and echoes unknowns", () => {
  assert.equal(dateWindowLabel("7d"), "last 7d");
  assert.equal(dateWindowLabel("weird"), "weird");
});

test("parseSortSpec parses valid values and falls back otherwise", () => {
  const fallback = { key: "updated", dir: "desc" } as const;
  const keys = ["updated", "created", "title"];
  assert.deepEqual(parseSortSpec("title-asc", keys, fallback), {
    key: "title",
    dir: "asc",
  });
  assert.deepEqual(parseSortSpec("bogus-asc", keys, fallback), fallback);
  assert.deepEqual(parseSortSpec("title", keys, fallback), fallback);
  assert.deepEqual(parseSortSpec(null, keys, fallback), fallback);
});

test("formatSortSpec round-trips through parseSortSpec", () => {
  const spec = { key: "created", dir: "asc" } as const;
  const keys = ["updated", "created", "title"];
  assert.deepEqual(
    parseSortSpec(formatSortSpec(spec), keys, {
      key: "updated",
      dir: "desc",
    }),
    spec,
  );
});

test("compareGroups sorts by updated desc with title tie-break", () => {
  const a = { title: "b", created_at: "", updated_at: "2026-08-01T00:00:00Z" };
  const b = { title: "a", created_at: "", updated_at: "2026-08-05T00:00:00Z" };
  const c = { title: "a", created_at: "", updated_at: "2026-08-01T00:00:00Z" };
  const spec = { key: "updated", dir: "desc" } as const;
  assert.ok(compareGroups(a, b, spec) > 0);
  assert.ok(compareGroups(b, a, spec) < 0);
  assert.ok(compareGroups(c, a, spec) < 0);
});

test("compareGroups sorts by created asc", () => {
  const a = { title: "x", created_at: "2026-01-01T00:00:00Z", updated_at: "" };
  const b = { title: "y", created_at: "2026-02-01T00:00:00Z", updated_at: "" };
  assert.ok(compareGroups(a, b, { key: "created", dir: "asc" }) < 0);
  assert.ok(compareGroups(a, b, { key: "created", dir: "desc" }) > 0);
});

test("compareGroups sorts titles naturally", () => {
  const g = (title: string) => ({ title, created_at: "", updated_at: "" });
  const spec = { key: "title", dir: "asc" } as const;
  assert.ok(compareGroups(g("release-2"), g("release-10"), spec) < 0);
  assert.ok(
    compareGroups(g("release-10"), g("release-2"), { key: "title", dir: "desc" }) < 0,
  );
});
