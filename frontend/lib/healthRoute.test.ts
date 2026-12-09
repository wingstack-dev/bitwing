import assert from "node:assert/strict";
import test from "node:test";
import { GET } from "../app/healthz/route.ts";

test("frontend health is a cheap API-independent response", async () => {
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async () => {
    throw new Error("the frontend liveness route must not call the Bitwing API");
  };
  try {
    const response = GET();
    assert.equal(response.status, 200);
    assert.equal(response.headers.get("content-type"), "text/plain; charset=utf-8");
    assert.equal(await response.text(), "ok\n");
  } finally {
    globalThis.fetch = originalFetch;
  }
});
