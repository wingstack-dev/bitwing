"use client";

import { useEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { toast } from "./Toasts";

const MENU_WIDTH = 180;

/** The parent owns the filter state and receives changes through onFilter. */
export function FilterableValue({
  label,
  value,
  onFilter,
  href,
  children,
}: {
  label: string;
  value: string;
  onFilter: (mode: "include" | "exclude") => void;
  href?: string;
  children: ReactNode;
}) {
  const [menu, setMenu] = useState<{ left: number; top: number } | null>(null);
  const menuRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!menu) return;
    const close = (e: MouseEvent) => {
      if (menuRef.current && !menuRef.current.contains(e.target as Node))
        setMenu(null);
    };
    const esc = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        setMenu(null);
      }
    };
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", esc, true);
    return () => {
      document.removeEventListener("mousedown", close);
      document.removeEventListener("keydown", esc, true);
    };
  }, [menu]);

  const open = (e: React.MouseEvent) => {
    e.stopPropagation();
    e.preventDefault();
    const r = (e.currentTarget as HTMLElement).getBoundingClientRect();
    const left = Math.min(r.left, window.innerWidth - MENU_WIDTH - 8);
    const top = Math.min(r.bottom + 4, window.innerHeight - 140);
    setMenu({ left, top });
  };

  const pick = (fn: () => void) => (e: React.MouseEvent) => {
    e.stopPropagation();
    fn();
    setMenu(null);
  };

  return (
    <>
      <span
        className="filterable"
        title={`Click to filter by ${label}`}
        onClick={open}
      >
        {children}
      </span>
      {menu &&
        createPortal(
          <div
            ref={menuRef}
            className="value-menu"
            style={{ left: menu.left, top: menu.top }}
            onClick={(e) => e.stopPropagation()}
          >
            <button onClick={pick(() => onFilter("include"))}>
              <span className="vm-icon">+</span> filter to “{value}”
            </button>
            <button onClick={pick(() => onFilter("exclude"))}>
              <span className="vm-icon">−</span> exclude “{value}”
            </button>
            <button
              onClick={pick(() => {
                navigator.clipboard.writeText(value);
                toast("Copied to clipboard", "success");
              })}
            >
              <span className="vm-icon">⧉</span> copy
            </button>
            {href && (
              <a href={href} onClick={() => setMenu(null)}>
                <span className="vm-icon">↗</span> view “{value}”
              </a>
            )}
          </div>,
          document.body,
        )}
    </>
  );
}
