import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import test from "node:test";

const sidebar = readFileSync(
  new URL("../components/Sidebar.tsx", import.meta.url),
  "utf8",
);
const home = readFileSync(new URL("../app/page.tsx", import.meta.url), "utf8");

test("dashboard navigation carries no section headings", () => {
  assert.doesNotMatch(sidebar, /title: "/);
});

test("human attention is consolidated into Home", () => {
  assert.doesNotMatch(sidebar, /href: "\/needs-you"/);
  assert.equal(
    existsSync(new URL("../app/needs-you/page.tsx", import.meta.url)),
    false,
  );
  assert.match(home, /getNeedsHumanInbox\(showAll\)/);
  assert.match(home, /id="needs-you"/);
  assert.match(home, /showAckAll=\{showAll\}/);
});

test("the Specs dashboard surface is absent", () => {
  assert.doesNotMatch(sidebar, /href: "\/specs"|label: "Specs"/);
  assert.equal(
    existsSync(new URL("../app/specs/page.tsx", import.meta.url)),
    false,
  );
});

test("ticket workspace documentation names each sidebar destination", () => {
  const docs = readFileSync(
    new URL("../../backend/internal/docs/pages/working.md", import.meta.url),
    "utf8",
  );
  assert.match(docs, /separate Tickets, Groups, and Queue entries/);
  for (const [path, label] of [
    ["/tasks", "Tickets"],
    ["/groups", "Groups"],
    ["/queue", "Queue"],
  ]) {
    assert.match(sidebar, new RegExp(`href: "${path}", label: "${label}"`));
  }
});
