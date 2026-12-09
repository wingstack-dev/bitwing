"use client";

import { useEffect, useState } from "react";

type Kind = "success" | "error" | "info";
type Toast = { id: number; kind: Kind; message: string };

const TTL_MS = 3500;

let nextId = 1;
let listeners: ((t: Toast) => void)[] = [];

/** Pushes to the global Toaster from any client module, no context plumbing. */
export function toast(message: string, kind: Kind = "info") {
  const t = { id: nextId++, kind, message };
  for (const fn of listeners) fn(t);
}

/** Mount once, in the root layout. */
export function Toaster() {
  const [toasts, setToasts] = useState<Toast[]>([]);

  useEffect(() => {
    const add = (t: Toast) => {
      setToasts((cur) => [...cur, t]);
      setTimeout(
        () => setToasts((cur) => cur.filter((x) => x.id !== t.id)),
        TTL_MS,
      );
    };
    listeners.push(add);
    return () => {
      listeners = listeners.filter((fn) => fn !== add);
    };
  }, []);

  if (toasts.length === 0) return null;

  return (
    <div className="toasts">
      {toasts.map((t) => (
        <div key={t.id} className={`toast ${t.kind}`} role="status">
          <span className="toast-dot" />
          <span className="toast-msg">{t.message}</span>
          <button
            aria-label="Dismiss"
            onClick={() => setToasts((cur) => cur.filter((x) => x.id !== t.id))}
          >
            ×
          </button>
        </div>
      ))}
    </div>
  );
}
