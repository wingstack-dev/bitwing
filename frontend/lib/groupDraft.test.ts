import assert from "node:assert/strict";
import test from "node:test";
import { groupCreatePayload, groupDraftReady } from "./groupDraft.ts";

test("a group draft keeps only the fields the operator filled in", () => {
  assert.deepEqual(
    groupCreatePayload({
      title: "  feature x  ",
      description: "",
      repo: "  ",
      parent: "",
      labels: "",
    }),
    { title: "feature x" },
  );
});

test("a group draft carries every optional field the CLI accepts", () => {
  assert.deepEqual(
    groupCreatePayload({
      title: "feature x",
      description: " what it collects ",
      repo: " bitwing ",
      parent: " G-3 ",
      labels: "perf, gates  parity,,",
    }),
    {
      title: "feature x",
      description: "what it collects",
      repo: "bitwing",
      parent: "G-3",
      labels: ["perf", "gates", "parity"],
    },
  );
});

test("a group draft is ready only once it has a title", () => {
  const blank = { title: "", description: "", repo: "", parent: "", labels: "" };
  assert.equal(groupDraftReady(blank), false);
  assert.equal(groupDraftReady({ ...blank, title: "   " }), false);
  assert.equal(groupDraftReady({ ...blank, title: "x" }), true);
});
