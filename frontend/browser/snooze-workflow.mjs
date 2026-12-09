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


const now = "2026-09-10T12:00:00Z";
const activityAt = new Date(Date.now() - 86400000).toISOString();
const olderUpdate = new Date(Date.now() - 2 * 86400000).toISOString();
const ownUntil = "2099-09-30T06:00:00.000Z";
const groupUntil = "2099-10-15T06:00:00.000Z";
let currentTime;
let tickets;
let groups;
let writes;
let failNextSnooze;
let failGroupList;
let failSnoozedTickets;
function resetFixtures() {
  currentTime = now;
  writes = [];
  failNextSnooze = true;
  failGroupList = false;
  failSnoozedTickets = false;
  const ticket = (id, title, group, extra = {}) => ({
    id,
    title,
    group,
    status: "triage",
    priority: "P2",
    labels: ["release"],
    due_at: "2099-12-01",
    created_at: now,
    updated_at: now,
    ...extra,
  });
  tickets = [
    ticket("BW-1", "Active ticket", "G-1", {
      updated_at: olderUpdate,
      last_activity_at: activityAt,
    }),
    ticket("BW-2", "Snoozed ticket", "G-1", { snoozed_until: ownUntil }),
    ticket("BW-3", "Expired snooze ticket", "G-1", {
      snoozed_until: "2000-01-01T07:00:00Z",
    }),
    ticket("BW-4", "Inherited ticket", "G-2", { status: "ready" }),
    ticket("BW-5", "Own and inherited ticket", "G-2", {
      snoozed_until: ownUntil,
    }),
  ];
  const group = (id, title, extra = {}) => ({
    id,
    title,
    status: "triage",
    complete: false,
    repo: "example",
    created_at: now,
    updated_at: now,
    ...extra,
  });
  groups = [
    group("G-1", "Active group"),
    group("G-2", "Snoozed group", { snoozed_until: groupUntil }),
    group("G-3", "Snoozed nested group", {
      parent: "G-1",
      snoozed_until: ownUntil,
    }),
  ];
}
resetFixtures();
function effective(record, isGroup) {
  let best =
    record.snoozed_until && record.snoozed_until > currentTime
      ? record.snoozed_until
      : undefined;
  let source;
  let parent = isGroup ? record.parent : record.group;
  while (parent) {
    const group = groups.find((group) => group.id === parent);
    if (!group) break;
    if (
      group.snoozed_until &&
      group.snoozed_until > currentTime &&
      (!best || group.snoozed_until > best)
    ) {
      best = group.snoozed_until;
      source = group.id;
    }
    parent = group.parent;
  }
  return {
    ...record,
    ...(best
      ? {
          effective_snoozed_until: best,
          ...(source ? { snoozed_by_group: source } : {}),
        }
      : {}),
  };
}
const visible = (record, filter = "active") =>
  filter === "all" ||
  Boolean(record.effective_snoozed_until) === (filter === "snoozed");
function tree(group, filter = "all") {
  const node = {
    ...effective(group, true),
    tickets: tickets
      .filter((ticket) => ticket.group === group.id)
      .map((ticket) => effective(ticket, false)),
    groups: groups
      .filter((child) => child.parent === group.id)
      .map((child) => tree(child, filter))
      .filter(Boolean),
  };
  return visible(node, filter) || node.groups.length ? node : null;
}
const roots = (filter) =>
  groups
    .filter((group) => !group.parent)
    .map((group) => tree(group, filter))
    .filter(Boolean);
function ticketPage(params) {
  const active = tickets
    .map((ticket) => effective(ticket, false))
    .filter((ticket) => visible(ticket, params.get("snooze") || "active"));
  const selected = active.filter(
    (ticket) =>
      !params.get("status") ||
      params.get("status").split(",").includes(ticket.status),
  );
  return {
    tickets: selected.slice(0, Number(params.get("limit")) || 50),
    facets: [
      {
        key: "status",
        label: "STATUS",
        options: ["triage", "ready"].map((value) => ({
          value,
          count: selected.filter((ticket) => ticket.status === value).length,
        })),
      },
    ],
    total: active.length,
    matched: selected.length,
    page: 1,
    pages: 1,
    groupCounts: Object.fromEntries(
      groups.map((group) => [
        group.id,
        selected.filter((ticket) => ticket.group === group.id).length,
      ]),
    ),
    limit: 50,
    snapshot: 5,
  };
}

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
  resetFixtures();
  const sinks = harness.newSinks();
  const context = await browser.newContext({
    ...harness.contextOptions(viewport),
    timezoneId: "America/Denver",
  });
  const page = await context.newPage();
  harness.attachListeners(page, sinks);
  const goto = (suffix) =>
    page.goto(`${baseURL}${suffix}`, { waitUntil: "networkidle" });
  const shot = async (name) => {
    const dismiss = page.getByRole("button", { name: "Dismiss", exact: true });
    while (await dismiss.count()) await dismiss.first().click();
    await page.evaluate(() => scrollTo(0, 0));
    const target = path.join(artifactDir, `${name}-${viewport.width}px.png`);
    await page.screenshot({ path: target, fullPage: true });
    return target;
  };
  const groupControls = () =>
    page.getByRole("group", { name: "Group snooze", exact: true });
  const ticketControls = () =>
    page
      .locator(".ticket-workspace-detail")
      .getByRole("group", { name: "Ticket snooze", exact: true });
  try {
    await goto("/");
    const ticketTriage = page.getByRole("region", {
      name: "Ticket triage 2",
      exact: true,
    });
    const groupTriage = page.getByRole("region", {
      name: "Group triage 1",
      exact: true,
    });
    assert.equal(
      await ticketTriage.locator('a[href="/tasks/BW-1"]').count(),
      1,
    );
    assert.equal(
      await ticketTriage.locator('a[href="/tasks/BW-3"]').count(),
      1,
    );
    assert.equal(
      await page.locator('a[href="/tasks/BW-2"]').isVisible(),
      false,
    );
    assert.equal(await groupTriage.locator('a[href="/groups/G-1"]').count(), 1);
    assert.equal(
      await groupTriage.locator('a[href="/groups/G-2"]').isVisible(),
      false,
    );
    await assertVisibleInsideViewport(
      ticketTriage.getByRole("heading"),
      "Ticket triage heading",
      viewport,
    );
    await assertVisibleInsideViewport(
      groupTriage.getByRole("heading"),
      "Group triage heading",
      viewport,
    );
    const homeScreenshot = await shot("home-triage");
    const snoozedTickets = page.locator("#snoozed-tickets");
    const snoozedGroups = page.locator("#snoozed-groups");
    assert.equal(await snoozedTickets.getAttribute("open"), null);
    assert.equal(await snoozedGroups.getAttribute("open"), null);
    for (const dropdown of [snoozedTickets, snoozedGroups]) {
      assert.equal(await dropdown.locator("summary svg").count(), 1);
      assert.equal(
        (await dropdown.locator("summary").textContent()).includes("⏰"),
        false,
      );
      await dropdown.locator("summary").click();
    }
    assert.equal(await snoozedTickets.locator(".triage-item").count(), 3);
    assert.equal(await snoozedGroups.locator(".triage-item").count(), 2);
    assert.equal(
      await snoozedGroups.locator('a[href="/groups/G-1"]').count(),
      0,
      "awake ancestor scaffolds stay out of the dropdown",
    );
    assert.equal(await snoozedTickets.locator(".snooze-badge").count(), 3);
    assert.equal(await snoozedGroups.locator(".snooze-badge").count(), 2);
    assert.equal(
      await snoozedTickets.getByRole("link", { name: /View all/ }).count(),
      0,
    );
    assert.equal(
      await snoozedGroups.getByRole("link", { name: /View all/ }).count(),
      0,
    );
    assert.equal(
      await snoozedTickets.locator('a[href="/tasks/BW-2"]').isVisible(),
      true,
    );
    const dropdownScreenshot = await shot("home-snoozed");

    await goto("/groups/G-1");
    const activity = page.locator('a[href="/tasks/BW-1"] .ticket-activity');
    assert.equal(await activity.getAttribute("data-activity-at"), activityAt);
    assert.match(await activity.textContent(), /1d ago/);
    assert.equal(
      await page
        .locator('a[href="/tasks/BW-3"] .ticket-activity')
        .getAttribute("data-activity-at"),
      now,
      "tickets without an activity projection retain updated-at fallback",
    );
    const hiddenMember = page.locator('a[href="/tasks/BW-2"]');
    assert.equal(await hiddenMember.locator(".snooze-badge").count(), 1);
    assert.match(
      await hiddenMember.locator(".snooze-badge").textContent(),
      /Sep 30, 2099/,
    );
    assert.equal(
      await hiddenMember.locator(".chip.c-label").count(),
      0,
      "alarm is not a regular label",
    );
    assert.equal(
      await page.locator('a[href="/tasks/BW-3"] .snooze-badge').count(),
      0,
      "expired own values do not create badges",
    );
    const groupScreenshot = await shot("group-snooze");
    const beforeExpiry = writes.length;
    currentTime = ownUntil;
    await page.reload({ waitUntil: "networkidle" });
    assert.equal(
      await hiddenMember.locator(".snooze-badge").count(),
      0,
      "effective badge disappears at exact expiry",
    );
    assert.equal(writes.length, beforeExpiry, "expiry reads must not write");
    assert.equal(
      tickets.find((ticket) => ticket.id === "BW-2").snoozed_until,
      ownUntil,
    );
    currentTime = now;

    await goto("/tasks?snooze=active");
    assert.equal(await page.locator("tbody tr").count(), 2);
    await page
      .getByRole("combobox", { name: "Snooze visibility", exact: true })
      .selectOption("snoozed");
    await page.waitForURL(
      (url) => url.searchParams.get("snooze") === "snoozed",
    );
    assert.equal(await page.locator("tbody tr").count(), 3);
    await goto("/tasks");
    await page.waitForURL(
      (url) => url.searchParams.get("snooze") === "snoozed",
    );
    await page.reload({ waitUntil: "networkidle" });
    assert.equal(await page.locator("tbody tr").count(), 3);
    await goto("/tasks?snooze=active");
    assert.equal(await page.locator("tbody tr").count(), 2);
    await goto("/groups?show=all&snooze=snoozed");
    assert.equal(
      await page.locator(".group-card").count(),
      2,
      "awake ancestor scaffold is not a snoozed group card",
    );
    await goto("/groups");
    await page.waitForURL(
      (url) => url.searchParams.get("snooze") === "snoozed",
    );
    await page.reload({ waitUntil: "networkidle" });
    assert.equal(await page.locator(".group-card").count(), 2);
    await page
      .getByRole("combobox", { name: "Snooze visibility", exact: true })
      .selectOption("all");
    await page.waitForURL((url) => url.searchParams.get("snooze") === "all");
    await page.getByRole("button", { name: "Expand all", exact: true }).click();
    assert.equal(await page.locator(".group-card").count(), 3);
    await page.getByRole("button", { name: "Collapse Active group", exact: true }).click();
    await goto("/groups?show=all&snooze=active");
    assert.equal(await page.locator(".group-card").count(), 1);
    await page
      .getByRole("button", { name: "Expand Active group", exact: true })
      .click();
    assert.equal(
      await page
        .locator('.group-card [data-ticket-id="BW-1"] .ticket-activity')
        .getAttribute("data-activity-at"),
      activityAt,
    );
    assert.match(
      await page
        .locator('.group-card [data-ticket-id="BW-1"] .ticket-activity')
        .textContent(),
      /1d ago/,
    );

    await goto("/tasks/BW-1");
    await ticketControls()
      .getByRole("textbox", { name: "Snooze until", exact: true })
      .count();
    await ticketControls()
      .getByLabel("Snooze until", { exact: true })
      .fill("2099-09-30");
    await ticketControls()
      .getByRole("button", { name: "Snooze", exact: true })
      .click();
    await ticketControls()
      .getByRole("alert")
      .filter({ hasText: "Fixture rejected snooze" })
      .waitFor();
    assert.equal(
      await ticketControls()
        .getByLabel("Snooze until", { exact: true })
        .inputValue(),
      "2099-09-30",
    );
    await ticketControls()
      .getByRole("button", { name: "Snooze", exact: true })
      .click();
    await ticketControls()
      .getByRole("button", { name: "Wake now", exact: true })
      .waitFor();
    assert.equal(
      writes.at(-1).body.until,
      ownUntil,
      "browser date becomes Denver midnight ISO",
    );
    assert.equal(writes.at(-1).body.actor, "ledger-owner");
    assert.equal(tickets[0].due_at, "2099-12-01");
    assert.deepEqual(tickets[0].labels, ["release"]);
    await ticketControls()
      .getByRole("button", { name: "Wake now", exact: true })
      .click();
    await ticketControls().getByText("Awake", { exact: true }).waitFor();
    assert.equal(tickets[0].snoozed_until, undefined);
    await goto("/tasks/BW-5");
    assert.match(await ticketControls().textContent(), /Quieted by G-2/);
    await ticketControls()
      .getByRole("button", { name: "Clear own snooze", exact: true })
      .click();
    await ticketControls()
      .getByRole("status")
      .filter({ hasText: "still snoozed by G-2" })
      .waitFor();
    assert.equal(await ticketControls().locator(".snooze-badge").count(), 1);
    assert.equal(
      tickets.find((ticket) => ticket.id === "BW-5").snoozed_until,
      undefined,
    );
    const inheritedScreenshot = await shot("inherited-snooze");
    await ticketControls()
      .getByRole("link", { name: "G-2", exact: true })
      .click();
    await groupControls()
      .getByRole("button", { name: "Wake now", exact: true })
      .click();
    await groupControls().getByText("Awake", { exact: true }).waitFor();
    assert.equal(
      groups.find((group) => group.id === "G-2").snoozed_until,
      undefined,
    );
    await groupControls()
      .getByLabel("Snooze until", { exact: true })
      .fill("2099-09-30");
    await groupControls()
      .getByRole("button", { name: "Snooze", exact: true })
      .click();
    await groupControls()
      .getByRole("button", { name: "Wake now", exact: true })
      .waitFor();
    assert.equal(groups.find((group) => group.id === "G-2").status, "triage");
    assert.equal(
      tickets.find((ticket) => ticket.id === "BW-4").status,
      "ready",
      "group snooze preserves member status",
    );
    await assertVisibleInsideViewport(
      groupControls().getByLabel("Snooze until", { exact: true }),
      "Snooze date",
      viewport,
    );
    await assertVisibleInsideViewport(
      groupControls().getByRole("button", { name: "Wake now", exact: true }),
      "Wake now",
      viewport,
    );
    const dimensions = await page.evaluate(() => ({
      width: innerWidth,
      document: document.documentElement.scrollWidth,
    }));
    assert.ok(
      dimensions.document <= dimensions.width,
      `snooze detail overflows: ${JSON.stringify(dimensions)}`,
    );

    for (const ticket of tickets) ticket.status = "ready";
    for (const group of groups) group.status = "done";
    await goto("/");
    await page
      .getByText("No tickets waiting in triage.", { exact: true })
      .waitFor();
    await page
      .getByText("No groups waiting in triage.", { exact: true })
      .waitFor();

    for (const ticket of tickets) delete ticket.snoozed_until;
    for (const group of groups) delete group.snoozed_until;
    await goto("/");
    await snoozedTickets.locator("summary").click();
    await snoozedGroups.locator("summary").click();
    await snoozedTickets
      .getByText("No snoozed tickets.", { exact: true })
      .waitFor();
    await snoozedGroups
      .getByText("No snoozed groups.", { exact: true })
      .waitFor();
    for (let index = 0; index < 9; index += 1) {
      tickets.push({
        ...tickets[0],
        id: `BW-${100 + index}`,
        title: `Deferred ticket ${index}`,
        snoozed_until: ownUntil,
      });
      groups.push({
        ...groups[0],
        id: `G-${100 + index}`,
        title: `Deferred group ${index}`,
        snoozed_until: ownUntil,
      });
    }
    await goto("/");
    await snoozedTickets.locator("summary").click();
    await snoozedGroups.locator("summary").click();
    assert.equal(await snoozedTickets.locator(".triage-item").count(), 8);
    assert.equal(await snoozedGroups.locator(".triage-item").count(), 8);
    assert.equal(
      await snoozedTickets
        .getByRole("link", { name: "View all 9 tickets →", exact: true })
        .getAttribute("href"),
      "/tasks?snooze=snoozed",
    );
    assert.equal(
      await snoozedGroups
        .getByRole("link", { name: "View all 9 groups →", exact: true })
        .getAttribute("href"),
      "/groups?show=all&snooze=snoozed",
    );
    failGroupList = true;
    failSnoozedTickets = true;
    await goto("/");
    await snoozedTickets.locator("summary").click();
    await snoozedGroups.locator("summary").click();
    await snoozedTickets
      .getByText("Could not load snoozed tickets. Refresh to try again.", {
        exact: true,
      })
      .waitFor();
    await snoozedGroups
      .getByText("Could not load snoozed groups. Refresh to try again.", {
        exact: true,
      })
      .waitFor();

    await page
      .getByText(
        "Could not load group triage. Open the groups list to try again.",
        { exact: true },
      )
      .waitFor();
    assert.equal(
      await page
        .getByText("No groups waiting in triage.", { exact: true })
        .count(),
      0,
    );
    assert.deepEqual(sinks.pageErrors, []);
    return {
      ...viewport,
      homeScreenshot,
      dropdownScreenshot,
      groupScreenshot,
      inheritedScreenshot,
    };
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
  if (req.method === "GET") {
    if (url.pathname === "/api/work/groups" && failGroupList)
      return json(res, 500, { error: "Fixture group list unavailable" });
    if (url.pathname === "/api/work/groups")
      return json(res, 200, roots(url.searchParams.get("snooze") || "active"));
    if (
      url.pathname === "/api/work/tickets" &&
      url.searchParams.get("snooze") === "snoozed" &&
      failSnoozedTickets
    )
      return json(res, 500, { error: "Fixture snoozed tickets unavailable" });
    if (url.pathname === "/api/work/tickets")
      return json(res, 200, ticketPage(url.searchParams));
    if (url.pathname === "/api/work/summary") {
      const active = tickets
        .map((ticket) => effective(ticket, false))
        .filter((ticket) => visible(ticket));
      return json(res, 200, {
        counts: {
          triage: active.filter((ticket) => ticket.status === "triage").length,
          ready: active.filter((ticket) => ticket.status === "ready").length,
        },
        open: active.length,
        open_by_priority: { P2: active.length },
        done_last_7d: 0,
        created_last_7d: tickets.length,
        urgent: [],
        recent_done: [],
      });
    }
    if (url.pathname === "/api/work/inbox")
      return json(res, 200, { items: [] });
    if (url.pathname === "/api/work/brief")
      return json(res, 200, { segments: [] });
    const groupMatch = url.pathname.match(/^\/api\/work\/groups\/(G-\d+)$/);
    if (groupMatch) {
      const group = groups.find((group) => group.id === groupMatch[1]);
      return json(
        res,
        group ? 200 : 404,
        group ? tree(group) : { error: "not found" },
      );
    }
    const ticketMatch = url.pathname.match(/^\/api\/work\/tickets\/(BW-\d+)$/);
    if (ticketMatch) {
      const ticket = tickets.find((ticket) => ticket.id === ticketMatch[1]);
      return json(
        res,
        ticket ? 200 : 404,
        ticket ? effective(ticket, false) : { error: "not found" },
      );
    }
    if (url.pathname.endsWith("/timeline")) return json(res, 200, []);
    return json(res, 404, { error: "not found" });
  }
  const match = url.pathname.match(
    /^\/api\/work\/(tickets|groups)\/([^/]+)\/snooze$/,
  );
  if (match && req.method === "POST") {
    let raw = "";
    for await (const chunk of req) raw += chunk;
    const body = JSON.parse(raw);
    writes.push({ path: url.pathname, body });
    if (failNextSnooze) {
      failNextSnooze = false;
      return json(res, 400, { error: "Fixture rejected snooze" });
    }
    const isGroup = match[1] === "groups";
    const record = (isGroup ? groups : tickets).find(
      (record) => record.id === match[2],
    );
    if (body.until) {
      record.snoozed_until = body.until;
      record.status = "triage";
    } else delete record.snoozed_until;
    return json(res, 200, effective(record, isGroup));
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
  await waitForPage(`${baseURL}/`, next, () => serverLogs);

  const artifactDir = path.join(tmpdir(), "bitwing-browser", "snooze-workflow");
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
