export const ACTIVE_INTERVAL_MS = 5_000;

export const MAX_INTERVAL_MS = 120_000;

/**
 * The clock's ceiling while a server change signal is arriving. The signal, not
 * the clock, is what makes a page current; this interval only covers a change
 * that slipped past the stream.
 */
export const SIGNALLED_INTERVAL_MS = 600_000;

/** Each further idle period of this length doubles the interval. */
export const IDLE_AFTER_MS = 60_000;

/**
 * Holds a refresh back until a keystroke or click has settled, so a re-render
 * never competes with the interaction that provoked it.
 */
export const INPUT_QUIET_MS = 1_000;

/** Floors the scheduler so the decision loop cannot spin. */
export const MIN_DELAY_MS = 250;

/**
 * minIntervalMs is the caller's own floor, for a refresh too expensive to run
 * at the shared active cadence.
 */
export type RefreshContext = {
  hidden: boolean;
  msSinceInput: number;
  msSinceRefresh: number;
  minIntervalMs?: number;
  /** True while a server change signal is arriving, which relaxes the clock. */
  signalled?: boolean;
};

/**
 * Returns how long a page waits between refreshes: the active cadence while a
 * human is working, doubling every idle period up to the ceiling.
 */
export function refreshIntervalMs(
  msSinceInput: number,
  minIntervalMs = 0,
  signalled = false,
): number {
  if (signalled) return Math.max(minIntervalMs, SIGNALLED_INTERVAL_MS);
  if (msSinceInput < IDLE_AFTER_MS)
    return Math.max(minIntervalMs, ACTIVE_INTERVAL_MS);
  const steps = Math.floor(msSinceInput / IDLE_AFTER_MS);
  const backedOff = Math.min(MAX_INTERVAL_MS, ACTIVE_INTERVAL_MS * 2 ** steps);
  return Math.max(minIntervalMs, backedOff);
}

/** Reports whether now is the moment to re-read the server; a hidden tab never is. */
export function shouldRefresh(ctx: RefreshContext): boolean {
  if (ctx.hidden) return false;
  if (ctx.msSinceInput < INPUT_QUIET_MS) return false;
  return (
    ctx.msSinceRefresh >=
    refreshIntervalMs(ctx.msSinceInput, ctx.minIntervalMs, ctx.signalled)
  );
}

/**
 * Returns how long a refresh the server has already asked for waits: past the
 * interaction that is still settling, past the caller's own floor, and no closer
 * to the last refresh than the active cadence, so a burst of writes is one thing
 * to look at rather than one refresh each. It does not wait out the backed-off
 * interval, which exists to decide when to ask a question this refresh already
 * has the answer to.
 */
export function owedDelayMs(ctx: RefreshContext): number {
  return Math.max(
    INPUT_QUIET_MS - ctx.msSinceInput,
    (ctx.minIntervalMs ?? 0) - ctx.msSinceRefresh,
    ACTIVE_INTERVAL_MS - ctx.msSinceRefresh,
    MIN_DELAY_MS,
  );
}

/**
 * Returns how long to sleep before deciding again. Callers stop the clock
 * entirely while hidden rather than asking for a delay.
 */
export function nextDelayMs(ctx: RefreshContext): number {
  const quietLeft = INPUT_QUIET_MS - ctx.msSinceInput;
  const dueIn =
    refreshIntervalMs(ctx.msSinceInput, ctx.minIntervalMs, ctx.signalled) -
    ctx.msSinceRefresh;
  return Math.max(quietLeft, dueIn, MIN_DELAY_MS);
}

/**
 * Reports whether a page just returned to should refresh at once rather than
 * wait out its interval. Tab flipping faster than the cadence reuses the screen.
 */
export function staleOnWake(
  msSinceRefresh: number,
  minIntervalMs = 0,
): boolean {
  return msSinceRefresh >= Math.max(minIntervalMs, ACTIVE_INTERVAL_MS);
}

/**
 * The loop's view of the outside world: current time and a one-shot timer.
 * useLiveRefresh supplies the browser's; tests supply a virtual clock. Timer
 * handles are opaque -- whatever setTimer returns is handed back to clearTimer.
 */
export type RefreshHost = {
  now: () => number;
  setTimer: (fn: () => void, ms: number) => unknown;
  clearTimer: (handle: unknown) => void;
};

/**
 * A running schedule. The caller feeds it the two signals it cannot observe for
 * itself and stops it when the view goes away.
 */
export type RefreshLoop = {
  noteInput: () => void;
  noteVisible: (visible: boolean) => void;
  /** The server says the data moved; refresh once the page is quiet. */
  noteChange: () => void;
  /** The change signal started or stopped arriving, which sets the clock's ceiling. */
  noteSignalling: (signalling: boolean) => void;
  stop: () => void;
};

export type RefreshLoopOptions = {
  /** Fetch once at the start, for views that mount with no data. */
  leading?: boolean;
  /** Seed the loop for a view that mounts in a background tab. */
  hidden?: boolean;
  /**
   * Floors this loop's cadence. The back-off, the quiet window and the
   * hidden-tab stop all still apply on top.
   */
  minIntervalMs?: number;
};

/**
 * Runs refresh on the shared live cadence: promptly while a human is working the
 * page, geometrically slower the longer it goes untouched, never while hidden.
 */
export function startRefreshLoop(
  refresh: () => void | Promise<void>,
  host: RefreshHost,
  {
    leading = false,
    hidden = false,
    minIntervalMs = 0,
  }: RefreshLoopOptions = {},
): RefreshLoop {
  let handle: unknown = null;
  let lastInput = host.now();
  let lastRefresh = host.now();
  let isHidden = hidden;
  let stopped = false;
  let signalled = false;
  // A leading refresh a hidden tab deferred: without it a view that mounts in
  // the background reads as empty, and staleOnWake would decline to fill it.
  let owed = leading;

  const clear = () => {
    if (handle !== null) {
      host.clearTimer(handle);
      handle = null;
    }
  };

  const context = (): RefreshContext => {
    const now = host.now();
    return {
      hidden: isHidden,
      msSinceInput: now - lastInput,
      msSinceRefresh: now - lastRefresh,
      minIntervalMs,
      signalled,
    };
  };

  // A refresh that rejects must not take the schedule down with it: a dead loop
  // reads as a frozen page rather than an error, and nothing ever rearms it.
  const run = async () => {
    owed = false;
    lastRefresh = host.now();
    try {
      await refresh();
    } catch {
      // Reporting a transient failure is the caller's business; the loop retries.
    }
  };

  const schedule = () => {
    clear();
    if (stopped || isHidden) return;
    const ctx = context();
    handle = host.setTimer(tick, owed ? owedDelayMs(ctx) : nextDelayMs(ctx));
  };

  const tick = async () => {
    handle = null;
    if (owed || shouldRefresh(context())) await run();
    schedule();
  };

  const wake = async () => {
    await run();
    schedule();
  };

  const noteInput = () => {
    if (stopped) return;
    const wasIdle = host.now() - lastInput >= IDLE_AFTER_MS;
    lastInput = host.now();
    // A page that had backed off holds a timer set for the long interval; the
    // human is back, so re-decide instead of waiting that delay out.
    if (wasIdle) schedule();
  };

  const noteVisible = (visible: boolean) => {
    if (stopped) return;
    isHidden = !visible;
    if (isHidden) {
      clear();
      return;
    }
    lastInput = host.now();
    if (owed || staleOnWake(host.now() - lastRefresh, minIntervalMs))
      void wake();
    else schedule();
  };

  // A change owes a refresh rather than taking one: the scheduler already knows
  // to wait out an interaction, and a burst collapses into one pass. Only the
  // first change of a burst arms the timer, because re-arming on each one lets a
  // stream faster than the floor push the refresh out for as long as it lasts.
  const noteChange = () => {
    if (stopped) return;
    const armed = owed && handle !== null;
    owed = true;
    if (!isHidden && !armed) schedule();
  };

  const noteSignalling = (signalling: boolean) => {
    if (stopped || signalling === signalled) return;
    signalled = signalling;
    schedule();
  };

  const stop = () => {
    stopped = true;
    clear();
  };

  if (!isHidden && owed) void wake();
  else schedule();

  return { noteInput, noteVisible, noteChange, noteSignalling, stop };
}
