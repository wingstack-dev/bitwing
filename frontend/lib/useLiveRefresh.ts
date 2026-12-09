"use client";

import { useEffect } from "react";
import { subscribeToChanges } from "./changeStream";
import {
  startRefreshLoop,
  type RefreshHost,
  type RefreshLoopOptions,
} from "./refresh";

// mousemove and scroll are absent because a cursor drifting over an untouched
// page would pin it to the active cadence.
const INPUT_EVENTS = ["keydown", "pointerdown", "wheel"] as const;

const browserHost: RefreshHost = {
  now: () => Date.now(),
  setTimer: (fn, ms) => setTimeout(fn, ms),
  clearTimer: (handle) => clearTimeout(handle as ReturnType<typeof setTimeout>),
};

/** The stream the server publishes ledger changes on, proxied same-origin. */
const CHANGES_URL = "/api/changes";

/**
 * Refreshes when the server says the ledger changed, and on a clock when no such
 * signal is arriving: promptly while the page is worked, geometrically slower as
 * it sits untouched, never while hidden. refresh must be stable across renders
 * (useCallback); the schedule restarts whenever it changes.
 */
export function useLiveRefresh(
  refresh: () => void | Promise<void>,
  {
    leading = false,
    minIntervalMs = 0,
  }: Pick<RefreshLoopOptions, "leading" | "minIntervalMs"> = {},
) {
  useEffect(() => {
    const loop = startRefreshLoop(refresh, browserHost, {
      leading,
      minIntervalMs,
      hidden: document.hidden,
    });
    const onInput = () => loop.noteInput();
    const onVisibility = () => loop.noteVisible(!document.hidden);

    for (const name of INPUT_EVENTS) {
      document.addEventListener(name, onInput, { passive: true });
    }
    document.addEventListener("visibilitychange", onVisibility);

    // A browser without EventSource, or a stream the server does not serve,
    // leaves the loop on its clock rather than leaving the page frozen.
    const stopStream =
      typeof EventSource === "undefined"
        ? () => {}
        : subscribeToChanges(
            {
              onStale: () => loop.noteChange(),
              onSignalling: (signalling) => loop.noteSignalling(signalling),
            },
            () => new EventSource(CHANGES_URL),
          );

    return () => {
      stopStream();
      loop.stop();
      for (const name of INPUT_EVENTS) {
        document.removeEventListener(name, onInput);
      }
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [refresh, leading, minIntervalMs]);
}
