import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { createServer } from "node:http";
import {
  cp,
  mkdir,
  mkdtemp,
  readFile,
  rm,
  stat,
  symlink,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { harness } from "./harness.mjs";

const frontendDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");


const now = "2026-08-02T00:00:00Z";
const fixtures = [
  {
    id: "BW-BROWSER-AGENT",
    title: "Agent-turn browser fixture",
    status: "in_flight",
    workflow_key: "ticket",
    workflow_version: 1,
    workflow_state: "in_flight",
    workflow_metadata: {
      name: "in_flight",
      label: "In flight",
      order: 30,
      queue: "now",
      turn: "agent",
    },
    priority: "P1",
    effort: "M",
    turn: "agent",
    created_at: now,
    updated_at: now,
  },
  {
    id: "BW-BROWSER-OWNER",
    title: "Owner-turn browser fixture",
    status: "in_flight",
    workflow_key: "ticket",
    workflow_version: 1,
    workflow_state: "in_flight",
    workflow_metadata: {
      name: "in_flight",
      label: "In flight",
      order: 30,
      queue: "now",
      turn: "agent",
    },
    priority: "P1",
    effort: "S",
    turn: "owner",
    created_at: now,
    updated_at: now,
  },
  {
    id: "BW-BROWSER-IDLE",
    title: "Blocked in-flight browser fixture",
    status: "in_flight",
    workflow_key: "ticket",
    workflow_version: 1,
    workflow_state: "in_flight",
    workflow_metadata: {
      name: "in_flight",
      label: "In flight",
      order: 30,
      queue: "now",
      turn: "agent",
    },
    priority: "P2",
    effort: "XS",
    turn: "",
    blocked_by: ["BW-BROWSER-AGENT"],
    created_at: now,
    updated_at: now,
  },
  {
    id: "BW-BROWSER-CUSTOM",
    title: "Custom workflow next fixture",
    status: "awaiting_sources",
    workflow_key: "research",
    workflow_version: 1,
    workflow_state: "awaiting_sources",
    workflow_metadata: {
      name: "awaiting_sources",
      label: "Awaiting sources",
      order: 20,
      queue: "next",
      turn: "agent",
    },
    priority: "P2",
    turn: "agent",
    created_at: now,
    updated_at: now,
  },
];

function json(res, status, value) {
  const body = JSON.stringify(value);
  res.writeHead(status, {
    "content-type": "application/json",
    "content-length": Buffer.byteLength(body),
  });
  res.end(body);
}

async function listen(server) {
  await new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", resolve);
  });
  return server.address().port;
}

async function freePort() {
  const reservation = createServer();
  const port = await listen(reservation);
  await new Promise((resolve, reject) =>
    reservation.close((err) => (err ? reject(err) : resolve())),
  );
  return port;
}

function run(command, args, env, cwd = frontendDir) {
  return new Promise((resolve, reject) => {
    const child = spawn(command, args, {
      cwd,
      env,
      stdio: ["ignore", "pipe", "pipe"],
    });
    let output = "";
    const append = (chunk) => {
      output += chunk;
      if (output.length > 40_000) output = output.slice(-40_000);
    };
    child.stdout.on("data", append);
    child.stderr.on("data", append);
    child.once("error", reject);
    child.once("exit", (code, signal) => {
      if (code === 0) resolve(output);
      else reject(new Error(`${command} exited ${code ?? signal}\n${output}`));
    });
  });
}

async function waitForPage(url, child, logs) {
  const deadline = Date.now() + 30_000;
  while (Date.now() < deadline) {
    if (child.exitCode != null) {
      throw new Error(`Next exited ${child.exitCode} before serving ${url}\n${logs()}`);
    }
    try {
      const response = await fetch(url);
      if (response.ok) return;
    } catch {
    }
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
  throw new Error(`Next did not serve ${url} within 30s\n${logs()}`);
}

async function stop(child) {
  if (!child || child.exitCode != null) return;
  child.kill("SIGTERM");
  await Promise.race([
    new Promise((resolve) => child.once("exit", resolve)),
    new Promise((resolve) => setTimeout(resolve, 2_000)),
  ]);
  if (child.exitCode == null) child.kill("SIGKILL");
}

async function closeServer(server) {
  if (!server.listening) return;
  await new Promise((resolve, reject) =>
    server.close((err) => (err ? reject(err) : resolve())),
  );
}

async function fileFingerprint(file) {
  try {
    const contents = await readFile(file);
    return createHash("sha256").update(contents).digest("hex");
  } catch (err) {
    if (err?.code === "ENOENT") return null;
    throw err;
  }
}

async function canonicalBuildSnapshot() {
  const files = [
    ["BUILD_ID", path.join(frontendDir, ".next", "BUILD_ID")],
    ["BITWING_API_BASE", path.join(frontendDir, ".next", "BITWING_API_BASE")],
    [
      path.join("server", "app", "queue", "page.js"),
      path.join(frontendDir, ".next", "server", "app", "queue", "page.js"),
    ],
    ["next-env.d.ts", path.join(frontendDir, "next-env.d.ts")],
    ["tsconfig.json", path.join(frontendDir, "tsconfig.json")],
  ];
  return Object.fromEntries(
    await Promise.all(
      files.map(async ([label, file]) => [label, await fileFingerprint(file)]),
    ),
  );
}

async function exists(file) {
  try {
    await stat(file);
    return true;
  } catch (err) {
    if (err?.code === "ENOENT") return false;
    throw err;
  }
}

async function prepareBrowserProject() {
  const projectDir = await mkdtemp(
    path.join(tmpdir(), "bitwing-browser-project-"),
  );
  try {
    for (const entry of [
      "app",
      "components",
      "lib",
      "public",
      "middleware.ts",
      "next.config.ts",
      "package.json",
      "pnpm-lock.yaml",
      "pnpm-workspace.yaml",
      "tsconfig.json",
    ]) {
      await cp(path.join(frontendDir, entry), path.join(projectDir, entry), {
        recursive: true,
      });
    }
    await symlink(
      path.join(frontendDir, "node_modules"),
      path.join(projectDir, "node_modules"),
      "dir",
    );
    return projectDir;
  } catch (err) {
    await rm(projectDir, { recursive: true, force: true });
    throw err;
  }
}

async function assertVisibleInsideViewport(locator, label, viewport) {
  assert.equal(await locator.count(), 1, `${label} must render exactly once`);
  assert.equal(await locator.isVisible(), true, `${label} must be visible`);
  await locator.scrollIntoViewIfNeeded();
  const box = await locator.boundingBox();
  assert.ok(box, `${label} must have a layout box`);
  assert.ok(box.x >= -0.5, `${label} clips the viewport's left edge: ${box.x}`);
  assert.ok(
    box.x + box.width <= viewport.width + 0.5,
    `${label} clips the viewport's right edge: ${box.x + box.width} > ${viewport.width}`,
  );
  assert.ok(box.y >= -0.5, `${label} clips the viewport's top edge: ${box.y}`);
  assert.ok(
    box.y + box.height <= viewport.height + 0.5,
    `${label} clips the viewport's bottom edge: ${box.y + box.height} > ${viewport.height}`,
  );
  const painted = await locator.evaluate((element) => {
    const style = getComputedStyle(element);
    const rect = element.getBoundingClientRect();
    const top = document.elementFromPoint(
      Math.min(innerWidth - 1, Math.max(0, rect.left + rect.width / 2)),
      Math.min(innerHeight - 1, Math.max(0, rect.top + rect.height / 2)),
    );
    return {
      opacity: Number(style.opacity),
      visibility: style.visibility,
      covered: !top || (!element.contains(top) && !top.contains(element)),
    };
  });
  assert.notEqual(painted.visibility, "hidden", `${label} is visibility:hidden`);
  assert.ok(painted.opacity > 0, `${label} is transparent`);
  assert.equal(painted.covered, false, `${label} is covered at its center point`);
}

// A turn chip that renders off-viewport or under another element tells the
// reader nothing, so visibility is asserted, not just presence.
async function assertRow(page, viewport, expectation) {
  const row = page.locator(`[data-ticket-id="${expectation.id}"]`);
  await assertVisibleInsideViewport(row, `${expectation.id} row`, viewport);
  const turn = row.locator(".queue-turn");
  assert.equal((await turn.textContent())?.trim(), `turn ${expectation.turn}`);
  await assertVisibleInsideViewport(turn, `${expectation.id} turn`, viewport);
  assert.equal(
    await turn.evaluate((el) => el.classList.contains(`turn-${el.textContent.trim().split(" ")[1]}`)),
    true,
    `${expectation.id} turn chip must carry its party's class so the owner's turn is tinted`,
  );
}

async function checkViewport(browser, baseURL, artifactDir, viewport) {
  const sinks = harness.newSinks();
  const opened = await harness.newInstrumentedPage(
    browser,
    { width: viewport.width, height: viewport.height, scheme: "dark" },
    sinks,
  );
  const httpFailures = [];
  opened.page.on("response", (response) => {
    if (response.status() >= 400) {
      httpFailures.push({ status: response.status(), url: response.url() });
    }
  });
  try {
    await opened.page.goto(`${baseURL}/queue`, {
      waitUntil: "networkidle",
      timeout: 20_000,
    });
    await opened.page.locator('[data-ticket-id="BW-BROWSER-IDLE"]').waitFor();
    for (const expectation of [
      { id: "BW-BROWSER-AGENT", turn: "agent" },
      { id: "BW-BROWSER-OWNER", turn: "owner" },
      { id: "BW-BROWSER-IDLE", turn: "none" },
      { id: "BW-BROWSER-CUSTOM", turn: "agent" },
    ]) {
      await assertRow(opened.page, viewport, expectation);
    }
    const customRow = opened.page.locator('[data-ticket-id="BW-BROWSER-CUSTOM"]');
    assert.equal(
      (await customRow.locator(".badge").textContent())?.trim(),
      "Awaiting sources",
    );
    const upNext = opened.page.locator(".card", {
      has: opened.page.getByRole("heading", { name: "Up next", exact: true }),
    });
    assert.equal(await upNext.locator('[data-ticket-id="BW-BROWSER-CUSTOM"]').count(), 1);
    assert.equal(await customRow.locator("button", { hasText: /defer|clear/ }).count(), 0);
    const dimensions = await opened.page.evaluate(() => ({
      viewport: innerWidth,
      document: document.documentElement.scrollWidth,
      body: document.body.scrollWidth,
    }));
    assert.ok(
      dimensions.document <= dimensions.viewport && dimensions.body <= dimensions.viewport,
      `queue overflows horizontally at ${viewport.width}px: ${JSON.stringify(dimensions)}`,
    );
    assert.deepEqual(sinks.pageErrors, [], `page errors at ${viewport.width}px`);
    assert.deepEqual(httpFailures, [], `HTTP failures at ${viewport.width}px`);
    const actionableFailures = sinks.failedRequests.filter((request) => {
      const url = new URL(request.url);
      return !(
        request.failure === "net::ERR_ABORTED" && url.searchParams.has("_rsc")
      );
    });
    assert.deepEqual(actionableFailures, [], `failed requests at ${viewport.width}px`);
    assert.deepEqual(sinks.consoleMessages, [], `console warnings/errors at ${viewport.width}px`);
    const screenshot = path.join(artifactDir, `queue-${viewport.width}px.png`);
    await opened.page.screenshot({ path: screenshot, fullPage: true });
    return { width: viewport.width, height: viewport.height, screenshot };
  } finally {
    await opened.context.close();
  }
}

const api = createServer((req, res) => {
  if (req.url === "/api/dashboard/settings") {
    return json(res, 200, { owner_actor: "ledger-owner" });
  }
  if (req.method !== "GET") return json(res, 405, { error: "method not allowed" });
  if (req.url === "/api/ledger") return json(res, 200, {
    host: "browser-fixture", state: "held", holder: "browser-fixture", held_here: true, released: false,
  });
  if (req.url === "/api/changes") {
    res.writeHead(200, { "content-type": "text/event-stream", "cache-control": "no-cache" });
    return res.end("event: hello\ndata: 1\n\n");
  }
  if (req.url?.startsWith("/api/work/queue")) return json(res, 200, fixtures);
  return json(res, 404, { error: "not found" });
});

let next;
let browser;
let browserProjectDir;
let results;
let failure;
const cleanupErrors = [];
const canonicalBefore = await canonicalBuildSnapshot();
try {
  browserProjectDir = await prepareBrowserProject();
  const apiPort = await listen(api);
  const dashboardPort = await freePort();
  const env = {
    ...process.env,
    NEXT_PUBLIC_API_BASE_URL: `http://127.0.0.1:${apiPort}`,
  };
  const nextBin = path.join(
    frontendDir,
    "node_modules",
    "next",
    "dist",
    "bin",
    "next",
  );
  await run(process.execPath, [nextBin, "build"], env, browserProjectDir);

  let serverLogs = "";
  next = spawn(
    process.execPath,
    [
      nextBin,
      "start",
      "--hostname",
      "127.0.0.1",
      "--port",
      String(dashboardPort),
    ],
    { cwd: browserProjectDir, env, stdio: ["ignore", "pipe", "pipe"] },
  );
  const appendServerLog = (chunk) => {
    serverLogs += chunk;
    if (serverLogs.length > 40_000) serverLogs = serverLogs.slice(-40_000);
  };
  next.stdout.on("data", appendServerLog);
  next.stderr.on("data", appendServerLog);
  const baseURL = `http://127.0.0.1:${dashboardPort}`;
  await waitForPage(`${baseURL}/queue`, next, () => serverLogs);

  const artifactDir = path.join(tmpdir(), "bitwing-browser", "queue-workflow");
  await mkdir(artifactDir, { recursive: true });
  browser = await harness.launchBrowser();
  results = [];
  for (const viewport of [
    { width: 1600, height: 1000 },
    { width: 820, height: 1000 },
    { width: 390, height: 844 },
  ]) {
    results.push(await checkViewport(browser, baseURL, artifactDir, viewport));
  }
} catch (err) {
  failure = err;
} finally {
  for (const cleanup of [
    async () => {
      if (browser) await browser.close();
    },
    async () => stop(next),
    async () => closeServer(api),
    async () => {
      if (browserProjectDir) {
        await rm(browserProjectDir, { recursive: true, force: true });
      }
    },
  ]) {
    try {
      await cleanup();
    } catch (err) {
      cleanupErrors.push(err);
    }
  }
}

try {
  assert.deepEqual(
    await canonicalBuildSnapshot(),
    canonicalBefore,
    "browser test must not alter the canonical production build",
  );
  assert.equal(
    browserProjectDir ? await exists(browserProjectDir) : false,
    false,
    "browser test must remove its disposable production project",
  );
} catch (err) {
  cleanupErrors.push(err);
}
if (failure) {
  if (cleanupErrors.length > 0) {
    throw new AggregateError(
      [failure, ...cleanupErrors],
      "browser test and cleanup failed",
    );
  }
  throw failure;
}
if (cleanupErrors.length > 0) {
  throw new AggregateError(cleanupErrors, "browser test cleanup failed");
}
console.log(
  JSON.stringify({ ok: true, canonical_unchanged: true, results }, null, 2),
);
