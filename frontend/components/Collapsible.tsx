"use client";

import { useState, type ReactNode } from "react";

export function Collapsible({
  title,
  children,
  defaultOpen = false,
}: {
  title: string;
  children: ReactNode;
  defaultOpen?: boolean;
}) {
  const [open, setOpen] = useState(defaultOpen);

  return (
    <div>
      <button
        type="button"
        className="collapsible-btn"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        <span className={`arrow ${open ? "open" : ""}`}>▶</span>
        {title}
      </button>
      {open ? <div className="collapsible-content">{children}</div> : null}
    </div>
  );
}
