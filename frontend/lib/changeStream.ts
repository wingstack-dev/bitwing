/**
 * The dashboard's half of the server change signal. The server publishes a token
 * that moves whenever the ledger does; a page refreshes when the token it reads
 * differs from the last one it stored, and otherwise leaves the server alone.
 *
 * The token is compared, never ordered: a server that restarts begins counting
 * again, and a value the page does not recognize means the same thing as a
 * larger one.
 */
export type ChangeEvent = { kind: "hello" | "change"; token: string };

export type ChangeDecision = {
  /** The token to remember for the next event. */
  token: string;
  /** Whether this event means the page's data is behind. */
  stale: boolean;
};

/**
 * Decides what one stream event means. The first hello of a page's life only
 * establishes the baseline, because the page has just read the server. A later
 * hello carries the token from a reconnection, so a change that happened while
 * the stream was down is caught there rather than lost.
 */
export function readChangeEvent(
  remembered: string | null,
  event: ChangeEvent,
): ChangeDecision {
  if (event.kind === "hello") {
    return {
      token: event.token,
      stale: remembered !== null && remembered !== event.token,
    };
  }
  return { token: event.token, stale: remembered !== event.token };
}

/** The parts of EventSource this module uses, so a test can supply its own. */
export type ChangeSource = {
  addEventListener: (
    type: string,
    listener: (event: { data: string }) => void,
  ) => void;
  close: () => void;
  /** EventSource's readyState; SOURCE_CLOSED once it has given up for good. */
  readyState?: number;
};

/** The readyState of an EventSource that will not try again by itself. */
export const SOURCE_CLOSED = 2;
/** The first wait before a closed stream is replaced; doubles to REOPEN_MAX_MS. */
export const REOPEN_BASE_MS = 2_000;
export const REOPEN_MAX_MS = 60_000;

/** What a reopen schedule needs from the environment; tests supply a clock. */
export type ChangeStreamTimers = {
  setTimer: (fn: () => void, ms: number) => unknown;
  clearTimer: (handle: unknown) => void;
};

const browserTimers: ChangeStreamTimers = {
  setTimer: (fn, ms) => setTimeout(fn, ms),
  clearTimer: (handle) => clearTimeout(handle as ReturnType<typeof setTimeout>),
};

/** The token a page last saw, shared across the sources that serve it. */
export type ChangeMemory = { remembered: string | null };

export type ChangeStreamHandlers = {
  /** The ledger moved; the page's data is behind. */
  onStale: () => void;
  /** Whether events are arriving, which tells a caller how much to trust its clock. */
  onSignalling: (signalling: boolean) => void;
};

/**
 * Opens one change stream and reports staleness. Returns the unsubscribe. A
 * dropped connection is the source's own business; EventSource retries it, and
 * each reconnection's hello re-checks the token against memory. A source that
 * gives up for good is keepChangeStreamOpen's business.
 */
export function startChangeStream(
  source: ChangeSource,
  { onStale, onSignalling }: ChangeStreamHandlers,
  memory: ChangeMemory = { remembered: null },
): () => void {
  const receive = (kind: ChangeEvent["kind"]) => (event: { data: string }) => {
    const decision = readChangeEvent(memory.remembered, {
      kind,
      token: event.data,
    });
    memory.remembered = decision.token;
    onSignalling(true);
    if (decision.stale) onStale();
  };

  source.addEventListener("hello", receive("hello"));
  source.addEventListener("change", receive("change"));
  source.addEventListener("error", () => onSignalling(false));
  source.addEventListener("open", () => onSignalling(true));

  return () => source.close();
}

/**
 * Keeps a stream open for as long as anyone listens. EventSource retries a
 * dropped connection by itself but gives up for good on a response it cannot
 * use, such as the 502 the dashboard's proxy answers while its API restarts. A
 * source that reports itself closed is replaced after a backoff that doubles to
 * a minute and resets once events arrive; the shared memory means the new
 * source's hello still reports a change made while no stream was open.
 */
export function keepChangeStreamOpen(
  open: () => ChangeSource,
  handlers: ChangeStreamHandlers,
  timers: ChangeStreamTimers = browserTimers,
): () => void {
  const memory: ChangeMemory = { remembered: null };
  let stopped = false;
  let attempts = 0;
  let pending: unknown = null;
  let stopCurrent = () => {};

  const scheduleReopen = () => {
    if (stopped || pending !== null) return;
    const delay = Math.min(REOPEN_MAX_MS, REOPEN_BASE_MS * 2 ** attempts);
    attempts += 1;
    pending = timers.setTimer(() => {
      pending = null;
      if (stopped) return;
      stopCurrent();
      connect();
    }, delay);
  };

  const connect = () => {
    const source = open();
    stopCurrent = startChangeStream(
      source,
      {
        onStale: handlers.onStale,
        onSignalling: (signalling) => {
          if (signalling) attempts = 0;
          handlers.onSignalling(signalling);
          if (!signalling && source.readyState === SOURCE_CLOSED) scheduleReopen();
        },
      },
      memory,
    );
  };

  connect();
  return () => {
    stopped = true;
    if (pending !== null) timers.clearTimer(pending);
    stopCurrent();
  };
}

type SharedStream = {
  stop: () => void;
  listeners: Set<ChangeStreamHandlers>;
  signalling: boolean;
};

let shared: SharedStream | null = null;

/**
 * Subscribes to the one change stream this page holds, opening it for the first
 * subscriber and closing it after the last leaves. Sharing matters because a
 * browser allows only a handful of connections per origin and a held stream
 * occupies one for as long as the page is open.
 */
export function subscribeToChanges(
  handlers: ChangeStreamHandlers,
  open: () => ChangeSource,
  timers: ChangeStreamTimers = browserTimers,
): () => void {
  if (shared === null) {
    const listeners = new Set<ChangeStreamHandlers>();
    const stream: SharedStream = {
      stop: () => {},
      listeners,
      signalling: false,
    };
    shared = stream;
    stream.stop = keepChangeStreamOpen(
      open,
      {
        onStale: () => {
          for (const listener of listeners) listener.onStale();
        },
        onSignalling: (signalling) => {
          stream.signalling = signalling;
          for (const listener of listeners) listener.onSignalling(signalling);
        },
      },
      timers,
    );
  }

  const stream = shared;
  stream.listeners.add(handlers);
  handlers.onSignalling(stream.signalling);

  return () => {
    stream.listeners.delete(handlers);
    if (stream.listeners.size === 0) {
      stream.stop();
      if (shared === stream) shared = null;
    }
  };
}
