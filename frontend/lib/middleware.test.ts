import assert from "node:assert/strict";
import test from "node:test";
import { NextRequest } from "next/server.js";
import { unstable_doesMiddlewareMatch } from "next/experimental/testing/server.js";
import { config, middleware } from "../middleware.ts";

for (const [method, path] of [["GET", "/api/work/tickets"], ["GET", "/"], ["POST", "/tasks"]]) {
  test(`reject rebinding Host on ${method} ${path}`, () => {
    assert.equal(unstable_doesMiddlewareMatch({ config, nextConfig: {}, url: path }), true);
    const request = new NextRequest(`http://evil.example:3200${path}`, {
      method,
      headers: { host: "evil.example:3200", origin: "http://evil.example:3200", "Next-Action": "create-ticket" },
    });
    assert.equal(middleware(request).status, 403);
  });
}

for (const host of ["localhost", "localhost:3200", "127.0.0.1:3200", "[::1]:3200", "LOCALHOST:3200"]) {
  test(`allow loopback Host ${host}`, () => {
    assert.equal(middleware(new NextRequest("http://localhost/", { headers: { host } })).status, 200);
  });
}

for (const host of ["", "localhost.evil.example", "localhost.", "127.0.0.2", "localhost:bad", "localhost@evil.example", "[::ffff:127.0.0.1]"]) {
  test(`reject Host ${JSON.stringify(host)}`, () => {
    assert.equal(middleware(new NextRequest("http://localhost/", { headers: { host } })).status, 403);
  });
}

test("attach the API token only to API requests", () => {
  const previous = process.env.BITWING_API_TOKEN;
  process.env.BITWING_API_TOKEN = "test-token";
  try {
    for (const path of ["/api", "/api/work/tickets", "/", "/tasks"]) {
      const response = middleware(new NextRequest(`http://localhost${path}`, { headers: { host: "localhost" } }));
      assert.equal(response.headers.get("x-middleware-request-authorization"), (path === "/api" || path.startsWith("/api/")) ? "Bearer test-token" : null);
    }
  } finally {
    if (previous === undefined) delete process.env.BITWING_API_TOKEN;
    else process.env.BITWING_API_TOKEN = previous;
  }
});
