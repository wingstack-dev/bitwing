import assert from "node:assert/strict";
import test from "node:test";
import {
  REOPEN_BASE_MS,
  SOURCE_CLOSED,
  keepChangeStreamOpen,
  readChangeEvent,
  startChangeStream,
  subscribeToChanges,
  type ChangeSource,
} from "./changeStream.ts";

test("the first hello only establishes the baseline", () => {
  assert.deepEqual(readChangeEvent(null, { kind: "hello", token: "7" }), {
    token: "7",
    stale: false,
  });
});

test("a hello after a reconnection reports the change it spanned", () => {
  assert.deepEqual(readChangeEvent("7", { kind: "hello", token: "9" }), {
    token: "9",
    stale: true,
  });
  assert.deepEqual(readChangeEvent("7", { kind: "hello", token: "7" }), {
    token: "7",
    stale: false,
  });
});

test("a token is compared, not ordered, so a restarted server still reports", () => {
  assert.equal(
    readChangeEvent("94", { kind: "change", token: "1" }).stale,
    true,
  );
});

test("a change repeating the token the page holds is not a change", () => {
  assert.equal(
    readChangeEvent("4", { kind: "change", token: "4" }).stale,
    false,
  );
});

function fakeSource() {
  const listeners = new Map<string, (event: { data: string }) => void>();
  let closed = false;
  const source: ChangeSource = {
    addEventListener: (type, listener) => listeners.set(type, listener),
    close: () => {
      closed = true;
    },
  };
  return {
    source,
    closed: () => closed,
    emit: (type: string, data = "") => listeners.get(type)?.({ data }),
  };
}

test("a stream reports staleness only after its baseline hello", () => {
  const fake = fakeSource();
  let stale = 0;
  const signalling: boolean[] = [];
  const stop = startChangeStream(fake.source, {
    onStale: () => stale++,
    onSignalling: (value) => signalling.push(value),
  });

  fake.emit("hello", "3");
  assert.equal(stale, 0, "the page had just read the server");

  fake.emit("change", "4");
  assert.equal(stale, 1);

  fake.emit("change", "4");
  assert.equal(stale, 1, "the same token twice is one change");

  fake.emit("error");
  assert.equal(
    signalling.at(-1),
    false,
    "a dropped stream returns the page to its clock",
  );

  fake.emit("hello", "6");
  assert.equal(stale, 2, "the reconnection caught the change it missed");
  assert.equal(signalling.at(-1), true);

  stop();
  assert.equal(fake.closed(), true);
});

test("every view on a page shares one stream", () => {
  const fake = fakeSource();
  let opened = 0;
  const open = () => {
    opened++;
    return fake.source;
  };

  let first = 0;
  let second = 0;
  const stopFirst = subscribeToChanges(
    { onStale: () => first++, onSignalling: () => {} },
    open,
  );
  const stopSecond = subscribeToChanges(
    { onStale: () => second++, onSignalling: () => {} },
    open,
  );
  assert.equal(opened, 1, "a second view opened a second connection");

  fake.emit("hello", "1");
  fake.emit("change", "2");
  assert.deepEqual([first, second], [1, 1], "a change reached only some views");

  stopFirst();
  assert.equal(
    fake.closed(),
    false,
    "the stream closed while a view still needed it",
  );
  stopSecond();
  assert.equal(fake.closed(), true, "the stream outlived its last view");
});

test("a view joining a live stream is told the signal is arriving", () => {
  const fake = fakeSource();
  const open = () => fake.source;
  const stopFirst = subscribeToChanges(
    { onStale: () => {}, onSignalling: () => {} },
    open,
  );
  fake.emit("open");

  const seen: boolean[] = [];
  const stopSecond = subscribeToChanges(
    { onStale: () => {}, onSignalling: (value) => seen.push(value) },
    open,
  );
  assert.deepEqual(seen, [true]);

  stopFirst();
  stopSecond();
});

function closableSource() {
  const fake = fakeSource();
  fake.source.readyState = 1;
  return fake;
}

function manualTimers() {
  const queue: { fn: () => void; ms: number; live: boolean }[] = [];
  return {
    queue,
    timers: {
      setTimer: (fn: () => void, ms: number) => {
        queue.push({ fn, ms, live: true });
        return queue.length - 1;
      },
      clearTimer: (handle: unknown) => {
        queue[handle as number].live = false;
      },
    },
    fire: (index: number) => {
      const entry = queue[index];
      if (entry.live) entry.fn();
    },
  };
}

test("a stream the browser gave up on is replaced and its hello still reports the gap", () => {
  const sources: ReturnType<typeof closableSource>[] = [];
  const clock = manualTimers();
  let stale = 0;
  const signals: boolean[] = [];
  const stop = keepChangeStreamOpen(
    () => {
      const fake = closableSource();
      sources.push(fake);
      return fake.source;
    },
    { onStale: () => stale++, onSignalling: (s) => signals.push(s) },
    clock.timers,
  );
  sources[0].emit("hello", "1");
  sources[0].source.readyState = SOURCE_CLOSED;
  sources[0].emit("error");
  assert.equal(clock.queue.length, 1);
  assert.equal(clock.queue[0].ms, REOPEN_BASE_MS);
  clock.fire(0);
  assert.equal(sources.length, 2);
  assert.ok(sources[0].closed(), "the dead source is closed before a new one opens");
  sources[1].emit("hello", "2");
  assert.equal(stale, 1, "the reconnection hello reports the change the outage hid");
  assert.equal(signals.at(-1), true);
  stop();
});

test("a source still retrying by itself is left alone", () => {
  let opened = 0;
  const clock = manualTimers();
  const fake = closableSource();
  const stop = keepChangeStreamOpen(
    () => {
      opened++;
      return fake.source;
    },
    { onStale: () => {}, onSignalling: () => {} },
    clock.timers,
  );
  fake.source.readyState = 0;
  fake.emit("error");
  assert.equal(clock.queue.length, 0);
  assert.equal(opened, 1);
  stop();
});

test("reopen waits double each time and stop cancels a pending one", () => {
  const sources: ReturnType<typeof closableSource>[] = [];
  const clock = manualTimers();
  const stop = keepChangeStreamOpen(
    () => {
      const fake = closableSource();
      sources.push(fake);
      return fake.source;
    },
    { onStale: () => {}, onSignalling: () => {} },
    clock.timers,
  );
  sources[0].source.readyState = SOURCE_CLOSED;
  sources[0].emit("error");
  clock.fire(0);
  sources[1].source.readyState = SOURCE_CLOSED;
  sources[1].emit("error");
  assert.equal(clock.queue[1].ms, REOPEN_BASE_MS * 2);
  stop();
  clock.fire(1);
  assert.equal(sources.length, 2, "a cancelled reopen opens nothing");
  assert.ok(sources[1].closed());
});
