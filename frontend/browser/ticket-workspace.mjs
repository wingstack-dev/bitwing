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


const now = "2026-09-13T00:00:00Z";
const makeTickets = () => ["ALPHA", "BETA", "GAMMA"].map((name, index) => ({
  id: `BW-BROWSER-${name}`,
  title: `${name} workspace fixture`,
  body: `Description for ${name}`,
  status: "in_flight",
  workflow_key: "ticket",
  workflow_version: 1,
  workflow_state: "in_flight",
  workflow_metadata: { name: "in_flight", label: "In flight", order: 30, queue: "now", turn: "agent" },
  priority: "P1",
  effort: "M",
  repo: "alpha",
  group: "BWG-BROWSER",
  turn: index === 1 ? "owner" : "agent",
  created_at: now,
  updated_at: now,
}));
let fixtures = makeTickets();
const groups = () => [{
  id: "BWG-BROWSER", title: "Workspace group", status: "in_flight",
  complete: false, repo: "alpha", tickets: fixtures, groups: [],
  created_at: now, updated_at: now,
}];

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
      path.join("server", "app", "tasks", "page.js"),
      path.join(frontendDir, ".next", "server", "app", "tasks", "page.js"),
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

async function checkViewport(browser, baseURL, artifactDir, viewport) {
  fixtures = makeTickets();
  const sinks = harness.newSinks();
  const { page, context } = await harness.newInstrumentedPage(
    browser, { ...viewport, scheme: "dark" }, sinks,
  );
  page.setDefaultTimeout(15_000);
  page.setDefaultNavigationTimeout(20_000);
  const list = page.locator(".ticket-workspace-list");
  const detail = page.locator(".ticket-workspace-detail");
  const row = (id) => list.locator(`[data-ticket-id="${id}"]`);
  const selected = async (id) => {
    await page.waitForURL((url) => url.searchParams.get("ticket") === id);
    await detail.locator(".editable-title").waitFor();
    await list.locator(`[data-ticket-id="${id}"].workspace-selected`).waitFor({ state: "attached" });
    assert.equal(await page.locator(".ticket-workspace.is-split").count(), 1);
  };
  const closed = async () => {
    await page.waitForURL((url) => !url.searchParams.has("ticket"));
    await detail.waitFor({ state: "hidden" });
    assert.equal(await page.locator(".ticket-workspace.is-split").count(), 0);
  };
  const focusList = async () => list.focus();
  const compactWorkspace = async () => {
    if (viewport.width < 1600) return;
    const box = await page.locator(".ticket-workspace-page").boundingBox();
    assert.ok(box && box.width <= 1120, `workspace spans ${box?.width}px`);
  };
  const first = "BW-BROWSER-ALPHA";
  const second = "BW-BROWSER-BETA";
  try {
    await context.addInitScript(() => localStorage.setItem("bw.groups.expanded", JSON.stringify({ "BWG-BROWSER": true })));
    await page.goto(`${baseURL}/groups?repo=alpha`, { waitUntil: "networkidle" });
    assert.equal(new URL(page.url()).pathname, "/groups");
    assert.equal(await page.locator('a.side-item[href="/groups"].active').count(), 1);
    await compactWorkspace();
    if (viewport.width >= 1600) {
      const card = page.locator(".group-card").first();
      await card.getByRole("button", { name: /Collapse/ }).click();
      const box = await card.boundingBox();
      assert.ok(box && box.height <= 58, `collapsed group spans ${box?.height}px`);
      await card.getByRole("button", { name: /Expand/ }).click();
    }
    await page.goto(`${baseURL}/queue?turn=agent`, { waitUntil: "networkidle" });
    assert.equal(new URL(page.url()).pathname, "/queue");
    assert.equal(await page.locator('a.side-item[href="/queue"].active').count(), 1);
    await compactWorkspace();
    await page.goto(`${baseURL}/tasks?repo=alpha`, { waitUntil: "networkidle" });
    assert.equal(await page.locator('a.side-item[href="/tasks"].active').count(), 1);
    await compactWorkspace();
    await row(first).waitFor();
    const fullWidth = (await list.boundingBox()).width;
    await row(first).getByRole("link", { name: first, exact: true }).click();
    await selected(first);
    assert.equal(new URL(page.url()).searchParams.get("repo"), "alpha");
    if (viewport.width >= 1000) {
      const rail = await list.boundingBox();
      const pane = await detail.boundingBox();
      assert.ok(rail.width < fullWidth / 2, "opening a ticket compacts the list");
      assert.ok(pane.x >= rail.x + rail.width, "detail opens to the right of the list");
    }
    await page.goBack();
    await closed();
    await page.goForward();
    await selected(first);

    if (viewport.width >= 1000) {
      const popupPromise = context.waitForEvent("page");
      await row(second).click({ modifiers: ["Control"] });
      const popup = await popupPromise;
      await popup.waitForLoadState("networkidle");
      assert.equal(new URL(popup.url()).searchParams.get("ticket"), second);
      assert.equal(new URL(page.url()).searchParams.get("ticket"), first, "modified clicks preserve the original pane");
      await popup.close();
      await focusList();
      await page.keyboard.press("j");
      await selected(second);
      await page.keyboard.press("ArrowUp");
      await selected(first);
      await page.keyboard.press("ArrowDown");
      await selected(second);
      await page.keyboard.press("k");
      await selected(first);
      await page.goBack();
      await selected(second);
      await focusList();
      await page.keyboard.press("j");
      await selected("BW-BROWSER-GAMMA");
      await page.keyboard.press("k");
      await selected(second);
      await page.keyboard.press("k");
      await selected(first);
      await list.locator(".f-status").click();
      await list.locator(".facet-menu").waitFor();
      await page.keyboard.press("Escape");
      await list.locator(".facet-menu").waitFor({ state: "hidden" });
      await selected(first);
      await focusList();
      await page.keyboard.press("l");
      assert.equal(await detail.evaluate((node) => node === document.activeElement || node.contains(document.activeElement)), true);
      await page.keyboard.press("h");
      assert.equal(await list.evaluate((node) => node === document.activeElement || node.contains(document.activeElement)), true);
      await page.keyboard.press("Enter");
      await closed();
      await focusList();
      await page.keyboard.press("Enter");
      await selected(first);
    }

    await detail.locator(".editable-title").click();
    const title = detail.locator(".title-input");
    await title.fill("Saved workspace title");
    await title.press("j");
    await title.press("k");
    await title.press("ArrowLeft");
    assert.equal(new URL(page.url()).searchParams.get("ticket"), first, "typing never changes tickets");
    await title.fill("Saved workspace title");
    await title.press("Enter");
    await detail.getByRole("heading", { name: "Saved workspace title", exact: true }).waitFor();
    await page.waitForFunction(() => document.querySelector('[data-ticket-id="BW-BROWSER-ALPHA"]')?.textContent.includes("Saved workspace title"));
    assert.equal(fixtures[0].title, "Saved workspace title");

    await detail.locator(".editable-title").click();
    await title.fill("Unsaved draft");
    await title.press("Escape");
    await selected(first);
    assert.equal(await detail.locator(".editable-title").textContent(), "Saved workspace title");
    const comment = detail.getByPlaceholder("Write a comment… (markdown supported)");
    await comment.fill("j k h l");
    await comment.press("Enter");
    await comment.press("Escape");
    await selected(first);
    assert.equal(await comment.inputValue(), "j k h l\n");
    await detail.focus();

    for (const mode of ["groups", "queue", "tasks"]) {
      const route = mode === "tasks" ? "tasks" : mode;
      await page.goto(`${baseURL}/${route}?ticket=${first}&repo=alpha`, { waitUntil: "networkidle" });
      assert.equal(new URL(page.url()).pathname, `/${route}`);
      if (mode === "groups" && viewport.width >= 1000) await list.getByRole("button", { name: "Expand all", exact: true }).click();
      await selected(first);
      assert.equal(new URL(page.url()).searchParams.get("repo"), "alpha");
      if (mode === "groups" && viewport.width >= 1000) {
        const repoChip = list.locator(".group-card").getByText("alpha", { exact: true });
        const valueMenu = page.locator(".value-menu");
        await repoChip.click();
        await valueMenu.waitFor();
        await page.keyboard.press("Escape");
        await valueMenu.waitFor({ state: "hidden" });
        await page.waitForLoadState("networkidle");
        assert.equal(new URL(page.url()).searchParams.get("ticket"), first, "Escape closes the value menu without closing its ticket");
        await selected(first);
        for (const menu of ["value", "facet"]) {
          if (menu === "value") await repoChip.click();
          else await list.locator(".f-status").click();
          const popup = menu === "value" ? valueMenu : list.locator(".facet-menu");
          await popup.waitFor();
          for (const key of ["j", "k"]) {
            await page.keyboard.press(key);
            await page.waitForLoadState("networkidle");
            assert.equal(new URL(page.url()).searchParams.get("ticket"), first, `${key} leaves ticket selection alone while the ${menu} menu is open`);
            await popup.waitFor();
          }
          await page.keyboard.press("Escape");
          await popup.waitFor({ state: "hidden" });
          await selected(first);
        }
      }
      if (mode === "groups") {
        await detail.evaluate((node) => node.scrollTo(0, 0));
        await page.screenshot({ path: path.join(artifactDir, `groups-${viewport.width}px.png`), fullPage: true });
      }
      if (viewport.width >= 1000) {
        await row(second).click();
        await selected(second);
        await row(first).click();
        await selected(first);
      }
    }
    const paneDimensions = await detail.evaluate((node) => ({ width: node.clientWidth, scroll: node.scrollWidth }));
    assert.ok(paneDimensions.scroll <= paneDimensions.width, `ticket pane overflows at ${viewport.width}px: ${JSON.stringify(paneDimensions)}`);
    await detail.evaluate((node) => node.scrollTo(0, 0));
    const screenshot = path.join(artifactDir, `workspace-${viewport.width}px.png`);
    await page.screenshot({ path: screenshot, fullPage: true });
    const dimensions = await page.evaluate(() => ({ width: innerWidth, scroll: document.documentElement.scrollWidth }));
    assert.ok(dimensions.scroll <= dimensions.width, `workspace overflows: ${JSON.stringify(dimensions)}`);
    await detail.focus();
    await page.keyboard.press("Escape");
    await closed();
    assert.equal(await row(first).isVisible(), true);
    await page.waitForFunction(() => document.activeElement?.getAttribute("data-ticket-id") === "BW-BROWSER-ALPHA");
    fixtures = Array.from({ length: 60 }, (_, index) => ({
      ...makeTickets()[0],
      id: `BW-BROWSER-PAGE-${index + 1}`,
      title: `Paged ticket ${index + 1}`,
    }));
    await page.goto(`${baseURL}/tasks`, { waitUntil: "networkidle" });
    await page.getByRole("button", { name: "Next page" }).click();
    await page.waitForURL((url) => url.searchParams.get("page") === "2");
    await page.getByText("Page 2 of 2").waitFor();
    await page.locator('[data-ticket-id="BW-BROWSER-PAGE-51"]').waitFor();
    assert.deepEqual(sinks.pageErrors, []);
    return { ...viewport, screenshot };
  } catch (error) {
    await page.screenshot({ path: path.join(artifactDir, `failure-${viewport.width}px.png`), fullPage: true });
    throw error;
  } finally {
    await context.close();
  }
}

const api = createServer(async (req, res) => {
  if (req.url === "/api/dashboard/settings") {
    return json(res, 200, { owner_actor: "ledger-owner" });
  }
  const url = new URL(req.url, "http://fixture");
  if (req.method === "GET") {
    if (url.pathname === "/api/work/groups") return json(res, 200, groups());
    if (url.pathname === "/api/work/queue") return json(res, 200, fixtures);
    if (url.pathname === "/api/work/tickets") return json(res, 200, {
      tickets: fixtures.slice(((Number(url.searchParams.get("page")) || 1) - 1) * 50, (Number(url.searchParams.get("page")) || 1) * 50), facets: [{ key: "status", label: "STATUS", options: [{ value: "in_flight", count: fixtures.length }] }], total: fixtures.length, matched: fixtures.length,
      page: Number(url.searchParams.get("page")) || 1, pages: Math.ceil(fixtures.length / 50), limit: 50, snapshot: 60,
      groupCounts: { in_flight: fixtures.length },
    });
    if (/\/(timeline|revisions)$/.test(url.pathname)) return json(res, 200, []);
    if (/\/(delivery-contract|report)$/.test(url.pathname)) return json(res, 200, null);
  }
  const match = url.pathname.match(/^\/api\/work\/tickets\/([^/]+)$/);
  if (match) {
    const ticket = fixtures.find((item) => item.id === match[1]);
    if (!ticket) return json(res, 404, { error: "not found" });
    if (req.method === "GET") return json(res, 200, ticket);
    if (req.method === "PATCH") {
      let body = "";
      for await (const chunk of req) body += chunk;
      Object.assign(ticket, JSON.parse(body));
      return json(res, 200, ticket);
    }
  }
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
  await waitForPage(`${baseURL}/tasks`, next, () => serverLogs);

  const artifactDir = path.join(tmpdir(), "bitwing-browser", "ticket-workspace");
  await mkdir(artifactDir, { recursive: true });
  browser = await harness.launchBrowser();
  results = [];
  for (const viewport of [
    { width: 1600, height: 1000 },
    { width: 1024, height: 900 },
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
