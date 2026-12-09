import assert from "node:assert/strict";
import { test } from "node:test";
import {
  ACTIVE_INTERVAL_MS,
  INPUT_QUIET_MS,
  MAX_INTERVAL_MS,
  startRefreshLoop,
  type RefreshHost,
} from "./refresh.ts";

const MINUTE = 60_000;

type Timer = { at: number; fn: () => void };

// A virtual clock, so a twenty-minute idle stretch is asserted in milliseconds.
// Each timer's callback runs to quiescence before the next one is due.
function harness() {
  let now = 0;
  let nextId = 1;
  const timers = new Map<number, Timer>();

  const host: RefreshHost = {
    now: () => now,
    setTimer: (fn, ms) => {
      const id = nextId++;
      timers.set(id, { at: now + ms, fn });
      return id;
    },
    clearTimer: (handle) => {
      timers.delete(handle as number);
    },
  };

  const settle = () => new Promise((resolve) => setImmediate(resolve));

  const advance = async (ms: number) => {
    const until = now + ms;
    for (;;) {
      let dueId = -1;
      let due: Timer | null = null;
      for (const [id, timer] of timers) {
        if (timer.at <= until && (due === null || timer.at < due.at)) {
          dueId = id;
          due = timer;
        }
      }
      if (due === null) break;
      timers.delete(dueId);
      now = due.at;
      due.fn();
      await settle();
    }
    now = until;
  };

  return { host, advance, settle, armed: () => timers.size, now: () => now };
}

test("an untouched page settles to the ceiling cadence", async () => {
  const h = harness();
  const at: number[] = [];
  startRefreshLoop(() => void at.push(h.now()), h.host);

  await h.advance(20 * MINUTE);

  const perSecondBaseline = (20 * MINUTE) / 1_000;
  assert.ok(
    at.length < perSecondBaseline / 20,
    `${at.length} refreshes in 20 idle minutes`,
  );
  const lastFiveMinutes = at.filter((t) => t > 15 * MINUTE);
  assert.ok(
    lastFiveMinutes.length <= 3,
    `${lastFiveMinutes.length} refreshes in the final five idle minutes`,
  );
  const finalGap = at[at.length - 1] - at[at.length - 2];
  assert.ok(finalGap >= MAX_INTERVAL_MS, `final gap was ${finalGap}ms`);
});

test("a hidden tab does no work at all", async () => {
  const h = harness();
  let calls = 0;
  const loop = startRefreshLoop(() => void calls++, h.host);

  loop.noteVisible(false);
  assert.equal(h.armed(), 0, "a hidden tab left a timer armed");

  await h.advance(10 * MINUTE);

  assert.equal(calls, 0);
  assert.equal(h.armed(), 0);
});

test("a tab that mounts hidden never arms a timer", async () => {
  const h = harness();
  let calls = 0;
  startRefreshLoop(() => void calls++, h.host, { hidden: true });

  await h.advance(10 * MINUTE);

  assert.equal(calls, 0);
  assert.equal(h.armed(), 0);
});

test("a tab brought back with aged data refreshes at once", async () => {
  const h = harness();
  let calls = 0;
  const loop = startRefreshLoop(() => void calls++, h.host);

  loop.noteVisible(false);
  await h.advance(10 * MINUTE);
  loop.noteVisible(true);
  await h.settle();

  assert.equal(calls, 1);
});

test("a tab flipped back before its data ages reuses what is on screen", async () => {
  const h = harness();
  let calls = 0;
  const loop = startRefreshLoop(() => void calls++, h.host);

  loop.noteVisible(false);
  await h.advance(ACTIVE_INTERVAL_MS - 1_000);
  loop.noteVisible(true);
  await h.settle();

  assert.equal(calls, 0);
});

test("a leading fetch deferred by a hidden tab happens when the tab is shown", async () => {
  const h = harness();
  let calls = 0;
  const loop = startRefreshLoop(() => void calls++, h.host, {
    leading: true,
    hidden: true,
  });
  await h.settle();
  assert.equal(calls, 0, "a hidden tab fetched on mount");

  loop.noteVisible(true);
  await h.settle();

  assert.equal(calls, 1);
});

test("a failing refresh does not stop the schedule", async () => {
  const h = harness();
  let calls = 0;
  startRefreshLoop(() => {
    calls += 1;
    return Promise.reject(new Error("server down"));
  }, h.host);

  await h.advance(4 * ACTIVE_INTERVAL_MS);

  assert.ok(calls >= 3, `only ${calls} attempts after the first failure`);
});

test("input after a long idle returns the page to the active cadence", async () => {
  const h = harness();
  let calls = 0;
  const loop = startRefreshLoop(() => void calls++, h.host);

  await h.advance(10 * MINUTE);
  const before = calls;

  loop.noteInput();
  await h.advance(2 * 1_000);

  assert.ok(calls > before, "a touched page did not refresh promptly");
});

test("a loop with its own floor never refreshes twice inside it", async () => {
  const h = harness();
  const at: number[] = [];
  const floor = 3 * ACTIVE_INTERVAL_MS;
  const loop = startRefreshLoop(() => void at.push(h.now()), h.host, {
    minIntervalMs: floor,
  });

  for (let elapsed = 0; elapsed < 5 * MINUTE; elapsed += 10_000) {
    loop.noteInput();
    await h.advance(10_000);
  }

  assert.ok(at.length > 0, "a floored loop never refreshed");
  const gaps = at.slice(1).map((t, i) => t - at[i]);
  assert.ok(
    gaps.every((gap) => gap >= floor),
    `refreshed ${Math.min(...gaps)}ms apart, under a ${floor}ms floor`,
  );
  assert.ok(
    at.length <= (5 * MINUTE) / floor + 1,
    `${at.length} refreshes in five active minutes`,
  );
});

test("a stopped loop disarms its schedule", async () => {
  const h = harness();
  let calls = 0;
  const loop = startRefreshLoop(() => void calls++, h.host);

  await h.advance(ACTIVE_INTERVAL_MS);
  const before = calls;
  loop.stop();
  assert.equal(h.armed(), 0);

  await h.advance(10 * MINUTE);

  assert.equal(calls, before);
});

test("a signalled page stops asking on the clock and refreshes on the change", async () => {
  const clocked = harness();
  const clockedAt: number[] = [];
  startRefreshLoop(() => void clockedAt.push(clocked.now()), clocked.host);
  await clocked.advance(20 * MINUTE);

  const h = harness();
  const at: number[] = [];
  const loop = startRefreshLoop(() => void at.push(h.now()), h.host);
  loop.noteSignalling(true);
  await h.advance(20 * MINUTE);

  assert.ok(
    at.length * 3 < clockedAt.length,
    `${at.length} signalled refreshes against ${clockedAt.length} on the clock alone`,
  );

  const before = at.length;
  loop.noteChange();
  await h.advance(MINUTE);
  assert.equal(at.length, before + 1, "the change did not reach the page");
});

test("a page whose signal drops falls back to the clock", async () => {
  const h = harness();
  const at: number[] = [];
  const loop = startRefreshLoop(() => void at.push(h.now()), h.host);
  loop.noteSignalling(true);
  await h.advance(5 * MINUTE);
  const whileSignalled = at.length;

  loop.noteSignalling(false);
  await h.advance(5 * MINUTE);
  assert.ok(
    at.length - whileSignalled > whileSignalled,
    "the clock never took over after the stream dropped",
  );
});

test("a change waits out the keystroke that arrived with it", async () => {
  const h = harness();
  const at: number[] = [];
  const loop = startRefreshLoop(() => void at.push(h.now()), h.host);
  loop.noteSignalling(true);

  await h.advance(5 * MINUTE);
  loop.noteInput();
  loop.noteChange();

  await h.advance(INPUT_QUIET_MS / 2);
  assert.equal(at.length, 0, "the refresh competed with the interaction");

  await h.advance(INPUT_QUIET_MS);
  assert.equal(
    at.length,
    1,
    "the refresh never arrived after the page went quiet",
  );
});

test("a change to a hidden tab is paid on the way back", async () => {
  const h = harness();
  const at: number[] = [];
  const loop = startRefreshLoop(() => void at.push(h.now()), h.host);
  loop.noteSignalling(true);
  loop.noteVisible(false);

  loop.noteChange();
  await h.advance(5 * MINUTE);
  assert.equal(at.length, 0, "a hidden tab refreshed");
  assert.equal(h.armed(), 0, "a hidden tab left a timer armed");

  loop.noteVisible(true);
  await h.settle();
  assert.equal(at.length, 1, "the change the tab missed was never paid");
});

test("a stream of changes costs less than the clock it replaced", async () => {
  const h = harness();
  const at: number[] = [];
  const loop = startRefreshLoop(() => void at.push(h.now()), h.host);
  loop.noteSignalling(true);

  // One write a second for a minute, which is what a busy agent looks like.
  for (let second = 0; second < 60; second++) {
    loop.noteChange();
    await h.advance(1_000);
  }

  const onTheClock = 60_000 / ACTIVE_INTERVAL_MS;
  assert.ok(
    at.length <= onTheClock,
    `${at.length} refreshes for 60 writes, against ${onTheClock} the worked-page clock allowed`,
  );
  assert.ok(at.length > 0, "a minute of writes reached the page not at all");
});

test("a caller's own floor survives a change signal", async () => {
  const h = harness();
  const at: number[] = [];
  const loop = startRefreshLoop(() => void at.push(h.now()), h.host, {
    minIntervalMs: 30_000,
  });
  loop.noteSignalling(true);

  for (let second = 0; second < 20; second++) {
    loop.noteChange();
    await h.advance(1_000);
  }

  assert.ok(
    at.length <= 1,
    `${at.length} refreshes in 20s against a 30s floor`,
  );
});

test("changes arriving faster than the floor still reach the page", async () => {
  const h = harness();
  const at: number[] = [];
  const loop = startRefreshLoop(() => void at.push(h.now()), h.host);
  loop.noteSignalling(true);

  for (let tick = 0; tick < 200; tick++) {
    loop.noteChange();
    await h.advance(200);
  }

  assert.ok(
    at.length > 0,
    "a rearming change stream starved the refresh entirely",
  );
  assert.ok(
    at.length <= 40_000 / ACTIVE_INTERVAL_MS,
    `${at.length} refreshes for 40s of 5Hz changes`,
  );
});
