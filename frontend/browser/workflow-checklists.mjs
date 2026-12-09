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
const original = {
  name: "release-checklist",
  version: 1,
  title: "Release checklist",
  instructions:
    "Verify the candidate before publishing. Every run keeps its own evidence.",
  created_at: now,
  steps: [
    {
      key: "verify",
      title: "Verify the candidate",
      instructions: "Run the focused checks and record their output.",
      required: true,
    },
    {
      key: "publish",
      title: "Publish the release",
      instructions: "Publish the verified candidate after approval.",
      required: true,
    },
    {
      key: "announce",
      title: "Share a release note",
      instructions: "Share a concise summary when useful.",
      required: false,
    },
  ],
};
let definitions;
let runs;
let writes;
let failPublish;
const resetFixtures = () => {
  definitions = [structuredClone(original)];
  runs = [];
  writes = [];
  failPublish = true;
};
resetFixtures();
const summary = (run) => ({
  ...run,
  steps: undefined,
  events: undefined,
  definition: undefined,
  required_done: run.steps.filter(
    (step) => step.required && step.status === "done",
  ).length,
  required_total: run.steps.filter((step) => step.required).length,
});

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
      path.join("server", "app", "workflows", "page.js"),
      path.join(frontendDir, ".next", "server", "app", "workflows", "page.js"),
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
  resetFixtures();
  const sinks = harness.newSinks();
  const { page, context } = await harness.newInstrumentedPage(
    browser,
    { ...viewport, scheme: "dark" },
    sinks,
  );
  const goto = (suffix) =>
    page.goto(`${baseURL}${suffix}`, { waitUntil: "networkidle" });
  const shot = async (name) => {
    await page.evaluate(() => scrollTo(0, 0));
    const target = path.join(artifactDir, `${name}-${viewport.width}px.png`);
    await page.screenshot({ path: target, fullPage: true });
    return target;
  };
  const step = (key) => page.locator(`#step-${key}`);
  const editStep = async (key) => {
    const row = step(key);
    if (
      (await row
        .locator(".workflow-step-heading")
        .getAttribute("aria-expanded")) === "false"
    )
      await row.locator(".workflow-step-heading").click();
    await row.getByRole("button", { name: "Update step", exact: true }).click();
    return row;
  };
  try {
    await goto("/workflows");
    await page.locator('[aria-label="Search workflows"]').fill("release");
    assert.equal(await page.locator(".workflow-template-card").count(), 1);
    await page.locator('[aria-label="Search workflows"]').fill("");
    await page.getByRole("link", { name: "New workflow", exact: true }).click();
    await page.getByLabel("Title", { exact: true }).fill("Browser checklist");
    await page.getByLabel("Name", { exact: false }).fill("browser-checklist");
    await page
      .getByLabel("Step 1 title", { exact: true })
      .fill("Check the result");
    await page.getByLabel("Step 1 key", { exact: true }).fill("check-result");
    await page
      .getByLabel("Step 1 instructions", { exact: true })
      .fill("Inspect the result and record evidence.");
    await page
      .getByRole("button", { name: "Publish workflow", exact: true })
      .click();
    await page
      .getByRole("alert")
      .filter({ hasText: "Fixture rejected publication" })
      .waitFor();
    assert.equal(
      await page.getByLabel("Title", { exact: true }).inputValue(),
      "Browser checklist",
    );
    await page
      .getByRole("button", { name: "Publish workflow", exact: true })
      .click();
    await page.waitForURL("**/workflows/templates/browser-checklist");
    assert.equal(
      definitions.find((definition) => definition.name === "browser-checklist")
        .steps.length,
      1,
    );

    await goto("/workflows/templates/release-checklist");
    await page
      .getByRole("button", { name: "Edit template", exact: true })
      .click();
    await page
      .getByLabel("Title", { exact: true })
      .fill("Preserved concurrent draft");
    definitions.push({
      ...structuredClone(original),
      version: 2,
      title: "Release checklist version two",
    });
    await page
      .getByRole("alert")
      .filter({ hasText: "Version 2 was published" })
      .waitFor({ timeout: 15000 });
    await page
      .getByRole("button", { name: "Publish new version", exact: true })
      .click();
    await page
      .getByRole("alert")
      .filter({ hasText: "version conflict" })
      .waitFor();
    assert.equal(
      writes.at(-1).body.expected_version,
      1,
      "editor must preserve its original concurrency baseline after auto-refresh",
    );
    assert.equal(
      await page.getByLabel("Title", { exact: true }).inputValue(),
      "Preserved concurrent draft",
    );
    await page
      .getByRole("button", {
        name: "Discard draft and load latest",
        exact: true,
      })
      .click();
    await page
      .getByRole("heading", {
        name: "Release checklist version two",
        exact: true,
      })
      .waitFor();
    await page.locator(".workflow-step > summary").first().click();
    await page.locator(".workflow-step > summary").first().click();
    const templateScreenshot = await shot("workflow-template");
    await page.getByRole("button", { name: "Start run", exact: true }).click();
    await page
      .getByLabel("Run title", { exact: true })
      .fill("Candidate release");
    await page.getByLabel("Repository", { exact: true }).fill("example-repo");
    await page
      .getByLabel("Context", { exact: true })
      .fill("Candidate v1.2.3 with a reproducible verification record.");
    await page.getByRole("button", { name: "Create run", exact: true }).click();
    await page.waitForURL("**/workflows/runs/WR-1");
    assert.equal(runs.length, 1);
    assert.equal(runs[0].version, 2);
    assert.equal(writes.at(-1).body.actor, "ledger-owner");
    assert.ok(writes.at(-1).body.idempotency_key);
    assert.equal(
      await page.getByText(original.instructions, { exact: true }).isVisible(),
      true,
      "run must show snapshotted overview",
    );
    assert.equal(
      await page
        .getByRole("button", { name: "Finish run", exact: true })
        .isDisabled(),
      true,
    );

    let row = await editStep("publish");
    assert.equal(
      await row
        .getByLabel("Status", { exact: true })
        .locator('option[value="done"]')
        .evaluate((option) => option.disabled),
      true,
    );
    await row.getByLabel("Status", { exact: true }).selectOption("blocked");
    await row
      .getByLabel("What is blocking this step?", { exact: true })
      .fill("Waiting for approval");
    await row.getByRole("button", { name: "Save step", exact: true }).click();
    await row
      .getByRole("button", { name: "Update step", exact: true })
      .waitFor();
    assert.equal(runs[0].steps[1].note, "Waiting for approval");

    row = await editStep("verify");
    await row.getByLabel("Status", { exact: true }).selectOption("done");
    await row
      .getByLabel("Evidence", { exact: false })
      .fill("Focused checks passed; artifact: /tmp/check-report.txt");
    await row.getByRole("button", { name: "Save step", exact: true }).click();
    await row
      .getByRole("button", { name: "Update step", exact: true })
      .waitFor();
    assert.equal(runs[0].steps[0].status, "done");
    assert.equal(writes.at(-1).body.expected_revision, 0);
    assert.ok(writes.at(-1).body.idempotency_key);
    const runScreenshot = await shot("workflow-run");

    row = await editStep("publish");
    await row.getByLabel("Status", { exact: true }).selectOption("done");
    await row
      .getByLabel("Evidence", { exact: false })
      .fill("Release artifact published and verified.");
    runs[0].steps[1].revision += 1;
    await row.getByRole("button", { name: "Save step", exact: true }).click();
    await row
      .getByRole("alert")
      .filter({ hasText: "revision conflict" })
      .waitFor();
    assert.equal(
      await row.getByLabel("Evidence", { exact: false }).inputValue(),
      "Release artifact published and verified.",
    );
    await row
      .getByRole("button", {
        name: "Keep draft and use latest revision",
        exact: true,
      })
      .click();
    await row.getByRole("button", { name: "Save step", exact: true }).click();
    await row
      .getByRole("button", { name: "Update step", exact: true })
      .waitFor();
    assert.equal(
      runs[0].status,
      "in_progress",
      "last required step does not finish run automatically",
    );
    assert.equal(
      await page
        .getByRole("button", { name: "Finish run", exact: true })
        .isEnabled(),
      true,
    );
    row = await editStep("announce");
    await row.getByLabel("Status", { exact: true }).selectOption("skipped");
    await row
      .getByLabel("Why are you skipping this step?", { exact: true })
      .fill("No announcement needed for this internal run.");
    await row.getByRole("button", { name: "Save step", exact: true }).click();
    await row
      .getByRole("button", { name: "Update step", exact: true })
      .waitFor();
    await assertVisibleInsideViewport(
      page.getByRole("button", { name: "Finish run", exact: true }),
      "Finish run",
      viewport,
    );
    await page.getByRole("button", { name: "Finish run", exact: true }).click();
    await page
      .getByLabel("Closing note (optional)", { exact: true })
      .fill("Release finished with evidence.");
    await page
      .getByRole("button", { name: "Confirm finish", exact: true })
      .click();
    await page
      .locator(".workflow-run-overview")
      .getByText("Run completed", { exact: false })
      .waitFor();
    assert.equal(runs[0].status, "done");
    assert.equal(
      await page
        .getByRole("button", { name: "Update step", exact: true })
        .count(),
      0,
    );
    await page.locator(".workflow-history > summary").click();
    assert.equal(
      await page
        .getByText("Release finished with evidence.", { exact: true })
        .isVisible(),
      true,
    );

    await goto("/workflows/templates/release-checklist");
    await page.getByRole("button", { name: "Start run", exact: true }).click();
    await page.getByRole("button", { name: "Create run", exact: true }).click();
    await page.waitForURL("**/workflows/runs/WR-2");
    await page.getByRole("button", { name: "Cancel run", exact: true }).click();
    await page
      .getByLabel("Reason for cancelling", { exact: true })
      .fill("Superseded by the verified run.");
    await page
      .getByRole("button", { name: "Confirm cancellation", exact: true })
      .click();
    await page
      .locator(".workflow-run-overview")
      .getByText("Run cancelled", { exact: false })
      .waitFor();
    assert.equal(runs[1].status, "cancelled");
    await goto("/workflows/runs?status=all");
    assert.equal(await page.locator(".workflow-run-card").count(), 2);
    await page.getByLabel("Status", { exact: true }).selectOption("done");
    await page
      .getByRole("button", { name: "Apply filters", exact: true })
      .click();
    await page.waitForURL((url) => url.searchParams.get("status") === "done");
    assert.equal(await page.locator(".workflow-run-card").count(), 1);
    await goto("/workflows/runs");
    await page.waitForURL((url) => url.searchParams.get("status") === "done");
    await page.reload({ waitUntil: "networkidle" });
    assert.equal(await page.locator(".workflow-run-card").count(), 1);
    await goto("/workflows/runs?status=all");
    assert.equal(await page.locator(".workflow-run-card").count(), 2);
    await assertVisibleInsideViewport(
      page.getByRole("button", { name: "Apply filters", exact: true }),
      "Apply filters",
      viewport,
    );
    const dimensions = await page.evaluate(() => ({
      viewport: innerWidth,
      document: document.documentElement.scrollWidth,
    }));
    assert.ok(
      dimensions.document <= dimensions.viewport,
      `runs overflow: ${JSON.stringify(dimensions)}`,
    );
    await page.locator('[aria-label="Search runs"]').fill("release");
    await page.locator('[aria-label="Search runs"]').fill("");
    const listScreenshot = await shot("workflow-runs");
    assert.deepEqual(sinks.pageErrors, []);
    assert.equal(
      writes.some((write) => /tickets|groups/.test(write.path)),
      false,
    );
    return { ...viewport, templateScreenshot, runScreenshot, listScreenshot };
  } catch (error) {
    await shot("failure");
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
  let body = {};
  if (req.method !== "GET") {
    let raw = "";
    for await (const chunk of req) raw += chunk;
    body = JSON.parse(raw || "{}");
    writes.push({ path: url.pathname, body });
  }
  if (url.pathname === "/api/work/workflow-definitions") {
    if (req.method === "GET")
      return json(res, 200, [
        ...new Map(
          definitions.map((definition) => [definition.name, definition]),
        ).values(),
      ]);
    if (failPublish) {
      failPublish = false;
      return json(res, 409, { error: "Fixture rejected publication" });
    }
    const latest =
      definitions
        .filter((definition) => definition.name === body.definition.name)
        .at(-1)?.version ?? 0;
    if (body.expected_version !== latest)
      return json(res, 409, { error: "version conflict" });
    const definition = {
      ...body.definition,
      version: latest + 1,
      created_at: now,
    };
    definitions.push(definition);
    return json(res, 201, definition);
  }
  if (url.pathname.startsWith("/api/work/workflow-definitions/")) {
    const name = url.pathname.split("/").at(-1);
    const version = Number(url.searchParams.get("version"));
    const definition = definitions
      .filter(
        (definition) =>
          definition.name === name &&
          (!version || definition.version === version),
      )
      .at(-1);
    return json(
      res,
      definition ? 200 : 404,
      definition ?? { error: "not found" },
    );
  }
  if (url.pathname === "/api/work/workflow-runs") {
    if (req.method === "GET") {
      const selected = runs
        .filter((run) =>
          ["status", "name", "repo"].every(
            (key) =>
              !url.searchParams.get(key) ||
              run[key] === url.searchParams.get(key),
          ),
        )
        .reverse();
      return json(res, 200, {
        runs: selected.map(summary),
        total: selected.length,
        page: 1,
        pages: 1,
        limit: 50,
      });
    }
    const definition = definitions.find(
      (definition) =>
        definition.name === body.name && definition.version === body.version,
    );
    const run = {
      id: `WR-${runs.length + 1}`,
      name: definition.name,
      version: definition.version,
      title: body.title || definition.title,
      repo: body.repo,
      context: body.context,
      actor: body.actor,
      status: "in_progress",
      definition: structuredClone(definition),
      steps: definition.steps.map((step) => ({
        ...step,
        status: "pending",
        revision: 0,
        updated_at: now,
      })),
      events: [
        {
          id: 1,
          kind: "started",
          to: "in_progress",
          actor: body.actor,
          created_at: now,
        },
      ],
      started_at: now,
      updated_at: now,
    };
    runs.push(run);
    return json(res, 201, run);
  }
  const match = url.pathname.match(
    /^\/api\/work\/workflow-runs\/(WR-\d+)(?:\/(.*))?$/,
  );
  if (match) {
    const run = runs.find((run) => run.id === match[1]);
    if (!run) return json(res, 404, { error: "not found" });
    if (req.method === "GET") return json(res, 200, run);
    if (match[2]?.startsWith("steps/")) {
      const step = run.steps.find((step) => step.key === match[2].slice(6));
      if (body.expected_revision !== step.revision)
        return json(res, 409, { error: "revision conflict" });
      if (body.status === "done" && !body.evidence?.trim())
        return json(res, 400, { error: "evidence required" });
      Object.assign(step, {
        status: body.status,
        evidence: body.evidence,
        note: body.note,
        actor: body.actor,
        revision: step.revision + 1,
      });
      run.events.push({
        id: run.events.length + 1,
        kind: "step",
        step: step.key,
        to: body.status,
        evidence: body.evidence,
        note: body.note,
        actor: body.actor,
        created_at: now,
      });
    } else if (match[2] === "finish") {
      run.status = "done";
      run.completed_at = now;
      run.events.push({
        id: run.events.length + 1,
        kind: "done",
        to: "done",
        note: body.note,
        actor: body.actor,
        created_at: now,
      });
    } else if (match[2] === "cancel") {
      run.status = "cancelled";
      run.completed_at = now;
      run.events.push({
        id: run.events.length + 1,
        kind: "cancelled",
        to: "cancelled",
        note: body.reason,
        actor: body.actor,
        created_at: now,
      });
    }
    return json(res, 200, run);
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
  await waitForPage(`${baseURL}/workflows`, next, () => serverLogs);

  const artifactDir = path.join(
    tmpdir(),
    "bitwing-browser",
    "workflow-checklists",
  );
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
