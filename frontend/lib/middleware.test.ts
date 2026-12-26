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

test("forward dashboard writes only from the matching browser origin or a non-browser client", () => {
  const previous = process.env.BITWING_API_TOKEN;
  process.env.BITWING_API_TOKEN = "test-token";
  try {
    const cases = [
      { method: "POST", origin: "http://localhost:3200", status: 200 },
      { method: "POST", origin: "http://localhost:3201", status: 403 },
      { method: "POST", origin: "http://127.0.0.1:3200", status: 403 },
      { method: "POST", origin: "null", status: 403 },
      { method: "POST", origin: "http://localhost:3200/tasks", status: 403 },
      { method: "POST", status: 200 },
      { method: "OPTIONS", origin: "http://localhost:3201", status: 403 },
      { method: "GET", origin: "http://localhost:3201", status: 200 },
      { method: "HEAD", origin: "http://localhost:3201", status: 200 },
    ];
    for (const { method, origin, status } of cases) {
      const response = middleware(new NextRequest("http://localhost:3200/api/work/tickets", {
        method,
        headers: { host: "localhost:3200", ...(origin === undefined ? {} : { origin }) },
      }));
      assert.equal(response.status, status, `${method} from ${origin ?? "CLI"}`);
      assert.equal(
        response.headers.get("x-middleware-request-authorization"),
        status === 200 ? "Bearer test-token" : null,
      );
    }
  } finally {
    if (previous === undefined) delete process.env.BITWING_API_TOKEN;
    else process.env.BITWING_API_TOKEN = previous;
  }
});
