import assert from "node:assert/strict";
import { test } from "node:test";
import {
  ACTIVE_INTERVAL_MS,
  IDLE_AFTER_MS,
  INPUT_QUIET_MS,
  MAX_INTERVAL_MS,
  MIN_DELAY_MS,
  nextDelayMs,
  refreshIntervalMs,
  shouldRefresh,
  staleOnWake,
} from "./refresh.ts";

test("a page in use refreshes on the active cadence", () => {
  assert.equal(refreshIntervalMs(0), ACTIVE_INTERVAL_MS);
  assert.equal(refreshIntervalMs(IDLE_AFTER_MS - 1), ACTIVE_INTERVAL_MS);
  assert.equal(
    shouldRefresh({
      hidden: false,
      msSinceInput: 2_000,
      msSinceRefresh: ACTIVE_INTERVAL_MS,
    }),
    true,
  );
});

test("an untouched page backs off geometrically to the ceiling", () => {
  assert.equal(refreshIntervalMs(IDLE_AFTER_MS), ACTIVE_INTERVAL_MS * 2);
  assert.equal(refreshIntervalMs(2 * IDLE_AFTER_MS), ACTIVE_INTERVAL_MS * 4);
  assert.equal(refreshIntervalMs(3 * IDLE_AFTER_MS), ACTIVE_INTERVAL_MS * 8);
  assert.equal(refreshIntervalMs(60 * IDLE_AFTER_MS), MAX_INTERVAL_MS);
});

test("the interval never shrinks as idle time grows", () => {
  let previous = 0;
  for (let ms = 0; ms <= 10 * IDLE_AFTER_MS; ms += 5_000) {
    const interval = refreshIntervalMs(ms);
    assert.ok(interval >= previous, `interval fell at ${ms}ms idle`);
    previous = interval;
  }
});

test("an idle page holds its refresh until the longer interval comes due", () => {
  const ctx = {
    hidden: false,
    msSinceInput: 5 * IDLE_AFTER_MS,
    msSinceRefresh: ACTIVE_INTERVAL_MS * 4,
  };
  assert.equal(shouldRefresh(ctx), false);
  assert.equal(
    shouldRefresh({ ...ctx, msSinceRefresh: MAX_INTERVAL_MS }),
    true,
  );
});

test("a hidden tab never refreshes", () => {
  assert.equal(
    shouldRefresh({
      hidden: true,
      msSinceInput: 10_000,
      msSinceRefresh: 10 * MAX_INTERVAL_MS,
    }),
    false,
  );
});

test("a refresh waits for the keystroke that provoked it to settle", () => {
  const ctx = {
    hidden: false,
    msSinceInput: 100,
    msSinceRefresh: 10 * ACTIVE_INTERVAL_MS,
  };
  assert.equal(shouldRefresh(ctx), false);
  assert.equal(nextDelayMs(ctx), INPUT_QUIET_MS - 100);
  assert.equal(shouldRefresh({ ...ctx, msSinceInput: INPUT_QUIET_MS }), true);
});

test("the next decision is scheduled for when the interval comes due", () => {
  assert.equal(
    nextDelayMs({ hidden: false, msSinceInput: 2_000, msSinceRefresh: 0 }),
    ACTIVE_INTERVAL_MS,
  );
  assert.equal(
    nextDelayMs({
      hidden: false,
      msSinceInput: 2_000,
      msSinceRefresh: ACTIVE_INTERVAL_MS - 1_000,
    }),
    1_000,
  );
});

test("an overdue page still sleeps the floor before deciding again", () => {
  assert.equal(
    nextDelayMs({
      hidden: false,
      msSinceInput: 30_000,
      msSinceRefresh: 10 * MAX_INTERVAL_MS,
    }),
    MIN_DELAY_MS,
  );
});

test("a page returning from the background refreshes only when stale", () => {
  assert.equal(staleOnWake(ACTIVE_INTERVAL_MS), true);
  assert.equal(staleOnWake(ACTIVE_INTERVAL_MS - 1), false);
});

test("a caller's own floor holds its refresh past the active cadence", () => {
  const floor = 15_000;
  assert.equal(refreshIntervalMs(0, floor), floor);
  const ctx = {
    hidden: false,
    msSinceInput: 2_000,
    msSinceRefresh: ACTIVE_INTERVAL_MS,
    minIntervalMs: floor,
  };
  assert.equal(shouldRefresh(ctx), false);
  assert.equal(shouldRefresh({ ...ctx, msSinceRefresh: floor }), true);
  assert.equal(nextDelayMs(ctx), floor - ACTIVE_INTERVAL_MS);
  assert.equal(staleOnWake(ACTIVE_INTERVAL_MS, floor), false);
  assert.equal(staleOnWake(floor, floor), true);
});

test("a caller's own floor never shortens the back-off", () => {
  const floor = 15_000;
  assert.equal(refreshIntervalMs(2 * IDLE_AFTER_MS, floor), 20_000);
  assert.equal(refreshIntervalMs(60 * IDLE_AFTER_MS, floor), MAX_INTERVAL_MS);
});
