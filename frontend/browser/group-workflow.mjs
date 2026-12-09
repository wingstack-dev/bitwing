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

const frontendDir = path.resolve(
  path.dirname(fileURLToPath(import.meta.url)),
  "..",
);


const now = "2026-09-09T00:00:00Z";
const statuses = ["triage", "ready", "in_flight", "done", "cancelled"];
const ticket = (status) => ({
  id: `BW-${status}`,
  title: `${status} ticket`,
  status,
  priority: "P2",
  created_at: now,
  updated_at: now,
});
const makeGroup = (id, status, extra = {}) => ({
  id,
  title: `${status} group`,
  status,
  complete: false,
  repo: "alpha",
  labels: ["workflow"],
  description: "Original writeup",
  created_at: now,
  updated_at: now,
  tickets: [],
  groups: [],
  ...extra,
});
function makeFixtures() {
  const child = makeGroup("BWG-CHILD", "ready", {
    title: "Nested ready group",
    parent: "BWG-DONE",
    repo: "beta",
  });
  return [
    makeGroup("BWG-TRIAGE", "triage"),
    makeGroup("BWG-READY", "ready", { repo: "beta" }),
    makeGroup("BWG-ACTIVE", "in_flight", {
      complete: true,
      tickets: [ticket("done")],
    }),
    makeGroup("BWG-DONE", "done", { groups: [child] }),
    makeGroup("BWG-CANCELLED", "cancelled"),
    makeGroup("BWG-EDIT", "in_flight", {
      title: "Editable group",
      tickets: statuses.map(ticket),
    }),
  ];
}
let fixtures = makeFixtures();
let failNextEdit = true;
const findGroup = (id, nodes = fixtures) =>
  nodes
    .flatMap((node) => [node, ...node.groups])
    .find((node) => node.id === id);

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
      throw new Error(
        `Next exited ${child.exitCode} before serving ${url}\n${logs()}`,
      );
    }
    try {
      const response = await fetch(url);
      if (response.ok) return;
    } catch {}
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
      path.join("server", "app", "groups", "page.js"),
      path.join(frontendDir, ".next", "server", "app", "groups", "page.js"),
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
  assert.notEqual(
    painted.visibility,
    "hidden",
    `${label} is visibility:hidden`,
  );
  assert.ok(painted.opacity > 0, `${label} is transparent`);
  assert.equal(
    painted.covered,
    false,
    `${label} is covered at its center point`,
  );
}

async function checkViewport(browser, baseURL, artifactDir, viewport) {
  fixtures = makeFixtures();
  failNextEdit = true;
  const sinks = harness.newSinks();
  const { page, context } = await harness.newInstrumentedPage(
    browser,
    { ...viewport, scheme: "dark" },
    sinks,
  );
  const goto = async (suffix) => {
    await page.goto(`${baseURL}${suffix}`, { waitUntil: "networkidle" });
  };
  const section = (status) =>
    page.locator(`button[aria-controls="groups-${status}"]`);
  const card = (id) => page.locator(`.group-card[id="${id}"]`);
  const visibleCards = async () =>
    (
      await page
        .locator(".group-card")
        .evaluateAll((nodes) => nodes.map((node) => node.id))
    ).sort();
  try {
    await goto("/groups");
    for (const status of statuses) {
      assert.equal(await section(status).count(), 1);
      assert.equal(
        await section(status).getAttribute("aria-expanded"),
        String(!["done", "cancelled"].includes(status)),
      );
    }
    assert.equal(
      await card("BWG-CHILD").isVisible(),
      true,
      "nested ready group must be visible independently of collapsed done parent",
    );
    assert.equal(
      await card("BWG-ACTIVE")
        .getByText("Completed", { exact: true })
        .isVisible(),
      true,
    );
    assert.equal(
      await card("BWG-ACTIVE").getByRole("combobox").inputValue(),
      "in_flight",
      "calculated completion must not change manual status",
    );
    await section("done").click();
    assert.equal(
      await card("BWG-DONE").getByText("Completed", { exact: true }).count(),
      0,
      "manual done does not imply calculated completion",
    );
    await page.reload({ waitUntil: "networkidle" });
    assert.equal(await section("done").getAttribute("aria-expanded"), "true");
    await section("done").click();

    await card("BWG-TRIAGE").getByText("alpha", { exact: true }).click();
    await page.getByRole("button", { name: "filter to “alpha”" }).click();
    await page.waitForURL((url) => url.searchParams.get("repo") === "alpha");
    assert.deepEqual(await visibleCards(), [
      "BWG-ACTIVE",
      "BWG-EDIT",
      "BWG-TRIAGE",
    ]);
    await card("BWG-EDIT")
      .getByRole("link", { name: "Edit", exact: true })
      .click();
    await page.getByRole("link", { name: "← groups" }).click();
    await page.waitForURL((url) => url.searchParams.get("repo") === "alpha");
    await page.reload({ waitUntil: "networkidle" });
    assert.equal(new URL(page.url()).searchParams.get("repo"), "alpha");
    await goto("/groups?repo=beta");
    assert.deepEqual(
      await visibleCards(),
      ["BWG-CHILD", "BWG-READY"],
      "explicit URL filter overrides stored alpha",
    );
    await goto("/groups?show=all");
    await card("BWG-TRIAGE").getByText("alpha", { exact: true }).click();
    await page.getByRole("button", { name: "exclude “alpha”" }).click();
    await page.waitForURL((url) => url.searchParams.get("repo") === "-alpha");
    assert.deepEqual(await visibleCards(), ["BWG-CHILD", "BWG-READY"]);
    await goto("/groups");
    await page.waitForURL((url) => url.searchParams.get("repo") === "-alpha");
    assert.deepEqual(await visibleCards(), ["BWG-CHILD", "BWG-READY"]);

    await goto("/groups?show=all");
    for (const locator of [
      page.locator(".search-input"),
      page.getByRole("button", { name: "Expand all", exact: true }),
      card("BWG-EDIT").getByRole("combobox"),
      card("BWG-EDIT").getByRole("link", { name: "Edit", exact: true }),
    ]) {
      await assertVisibleInsideViewport(
        locator,
        await locator.evaluate(
          (node) =>
            node.getAttribute("aria-label") ||
            node.textContent ||
            node.getAttribute("placeholder"),
        ),
        viewport,
      );
    }
    const listScreenshot = path.join(
      artifactDir,
      `groups-${viewport.width}px.png`,
    );
    await page.screenshot({ path: listScreenshot, fullPage: true });

    await card("BWG-EDIT")
      .getByRole("link", { name: "Edit", exact: true })
      .click();
    await page.getByRole("button", { name: "Edit group", exact: true }).click();
    await page.getByLabel("Title", { exact: true }).fill("Saved group title");
    await page
      .getByLabel("Writeup", { exact: true })
      .fill("Preserved writeup draft");
    await page.getByLabel("repo", { exact: true }).fill("gamma");
    await page.getByLabel("labels", { exact: true }).fill("one, two");
    await page
      .getByRole("button", { name: "Save changes", exact: true })
      .click();
    await page
      .getByRole("alert")
      .filter({ hasText: "Fixture rejected edit" })
      .waitFor();
    assert.equal(
      await page.getByLabel("Title", { exact: true }).inputValue(),
      "Saved group title",
    );
    assert.equal(
      await page.getByLabel("Writeup", { exact: true }).inputValue(),
      "Preserved writeup draft",
    );
    assert.equal(
      await page.getByLabel("repo", { exact: true }).inputValue(),
      "gamma",
    );
    assert.equal(
      await page.getByLabel("labels", { exact: true }).inputValue(),
      "one, two",
    );
    await page
      .getByRole("button", { name: "Save changes", exact: true })
      .click();
    await page
      .getByRole("heading", { name: "Saved group title", exact: true })
      .waitFor();
    assert.equal(findGroup("BWG-EDIT").description, "Preserved writeup draft");
    assert.deepEqual(findGroup("BWG-EDIT").labels, ["one", "two"]);
    for (const status of statuses) {
      await page
        .getByRole("combobox", { name: "Group status", exact: true })
        .selectOption(status);
      await page.waitForFunction(
        (status) =>
          document.querySelector('[aria-label="Group status"]').value ===
            status &&
          !document.querySelector('[aria-label="Group status"]').disabled,
        status,
      );
      assert.equal(findGroup("BWG-EDIT").status, status);
      assert.equal(findGroup("BWG-EDIT").tickets.length, 5);
    }
    const doneTickets = page
      .locator("details")
      .filter({ has: page.locator("summary .badge", { hasText: /^done$/ }) });
    assert.equal(await doneTickets.getAttribute("open"), null);
    await doneTickets.locator("summary").click();
    await page.reload({ waitUntil: "networkidle" });
    assert.notEqual(await doneTickets.getAttribute("open"), null);
    await assertVisibleInsideViewport(
      page.getByRole("button", { name: "Edit group", exact: true }),
      "Edit group",
      viewport,
    );
    await assertVisibleInsideViewport(
      page.getByRole("combobox", { name: "Group status", exact: true }),
      "Group status",
      viewport,
    );
    const dimensions = await page.evaluate(() => ({
      viewport: innerWidth,
      document: document.documentElement.scrollWidth,
    }));
    assert.ok(
      dimensions.document <= dimensions.viewport,
      `detail overflows: ${JSON.stringify(dimensions)}`,
    );
    assert.deepEqual(sinks.pageErrors, []);
    const detailScreenshot = path.join(
      artifactDir,
      `group-detail-${viewport.width}px.png`,
    );
    await page.screenshot({ path: detailScreenshot, fullPage: true });
    return { ...viewport, listScreenshot, detailScreenshot };
  } catch (error) {
    await page.screenshot({
      path: path.join(artifactDir, `failure-${viewport.width}px.png`),
      fullPage: true,
    });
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
  if (req.method === "GET" && url.pathname === "/api/work/groups")
    return json(res, 200, fixtures);
  const match = url.pathname.match(/^\/api\/work\/groups\/([^/]+)$/);
  if (match) {
    const group = findGroup(match[1]);
    if (!group) return json(res, 404, { error: "not found" });
    if (req.method === "GET") return json(res, 200, group);
    if (req.method === "PATCH") {
      let body = "";
      for await (const chunk of req) body += chunk;
      const fields = JSON.parse(body);
      if (fields.title && failNextEdit) {
        failNextEdit = false;
        return json(res, 409, { error: "Fixture rejected edit" });
      }
      Object.assign(group, fields);
      return json(res, 200, group);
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
  await waitForPage(`${baseURL}/groups`, next, () => serverLogs);

  const artifactDir = path.join(tmpdir(), "bitwing-browser", "group-workflow");
  await mkdir(artifactDir, { recursive: true });
  browser = await harness.launchBrowser();
  results = [];
  for (const viewport of [
    { width: 1600, height: 1000 },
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
