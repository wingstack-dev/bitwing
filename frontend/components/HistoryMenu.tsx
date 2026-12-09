"use client";

import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import type { Revision } from "@/lib/api";
import { TimeAgo } from "./TimeAgo";

const MENU_WIDTH = 360;

function preview(value: string): string {
  const line = value.trim().split("\n")[0] ?? "";
  return line.length > 64 ? `${line.slice(0, 61)}…` : line;
}

/** Revisions load when the menu first opens. */
export function HistoryMenu({
  load,
  onRestore,
}: {
  load: () => Promise<Revision[]>;
  onRestore: (rev: Revision) => void;
}) {
  const [open, setOpen] = useState(false);
  const [revs, setRevs] = useState<Revision[] | null>(null);
  const [pos, setPos] = useState({ left: 0, top: 0 });
  const menuRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => {
      if (menuRef.current && !menuRef.current.contains(e.target as Node))
        setOpen(false);
    };
    const esc = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpen(false);
    };
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", esc);
    return () => {
      document.removeEventListener("mousedown", close);
      document.removeEventListener("keydown", esc);
    };
  }, [open]);

  const toggle = (e: React.MouseEvent) => {
    e.stopPropagation();
    const r = (e.currentTarget as HTMLElement).getBoundingClientRect();
    setPos({
      left: Math.max(8, Math.min(r.left, window.innerWidth - MENU_WIDTH - 8)),
      top: r.bottom + 6,
    });
    setOpen((o) => !o);
    setRevs(null);
    load().then(setRevs);
  };

  return (
    <>
      <button
        className="btn-ghost btn-sm"
        title="Version history"
        onClick={toggle}
      >
        history
      </button>
      {open &&
        createPortal(
          <div
            ref={menuRef}
            className="value-menu history-menu"
            style={{ left: pos.left, top: pos.top }}
            onClick={(e) => e.stopPropagation()}
          >
            {revs === null && <div className="empty">Loading…</div>}
            {revs?.length === 0 && (
              <div className="empty">
                No versions yet. They appear after the first edit.
              </div>
            )}
            {revs?.map((r) => (
              <button
                key={r.id}
                title="Restore this version"
                onClick={() => {
                  setOpen(false);
                  onRestore(r);
                }}
              >
                <span className="history-field">{r.field}</span>
                <span className="history-preview">{preview(r.value)}</span>
                <TimeAgo iso={r.created_at} />
              </button>
            ))}
          </div>,
          document.body,
        )}
    </>
  );
}
