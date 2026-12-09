"use client";

import { useSyncExternalStore } from "react";

// One interval serves every label on the page: a dense table holds hundreds,
// and a timer each turns an idle page into hundreds of re-renders a minute.
const RELATIVE_CLOCK_MS = 30_000;

const listeners = new Set<() => void>();
let ticks = 0;
let timer: ReturnType<typeof setInterval> | null = null;

function notify() {
  ticks += 1;
  for (const listener of listeners) listener();
}

function start() {
  if (timer === null) timer = setInterval(notify, RELATIVE_CLOCK_MS);
}

function stop() {
  if (timer !== null) {
    clearInterval(timer);
    timer = null;
  }
}

function onVisibility() {
  if (document.hidden) stop();
  else {
    notify();
    start();
  }
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  if (listeners.size === 1) {
    document.addEventListener("visibilitychange", onVisibility);
    if (!document.hidden) start();
  }
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0) {
      stop();
      document.removeEventListener("visibilitychange", onVisibility);
    }
  };
}

/** Stops entirely while the tab is hidden and restates once on return. */
export function useRelativeClock(): number {
  return useSyncExternalStore(
    subscribe,
    () => ticks,
    () => 0,
  );
}
