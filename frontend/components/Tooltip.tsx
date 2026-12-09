"use client";

import {
  cloneElement,
  isValidElement,
  useCallback,
  useEffect,
  useRef,
  useState,
  type ReactElement,
  type ReactNode,
} from "react";
import { createPortal } from "react-dom";

const SHOW_DELAY_MS = 350;
const GAP = 8;

type Pos = { left: number; top: number };

/**
 * Tooltip shows `content` near its child on hover or keyboard focus. It
 * renders through a portal so it never clips inside overflow containers.
 *
 *   <Tooltip content="Full timestamp"><span>3m ago</span></Tooltip>
 */
export function Tooltip({
  content,
  children,
  style,
}: {
  content: ReactNode;
  children: ReactNode;
  style?: React.CSSProperties;
}) {
  const [pos, setPos] = useState<Pos | null>(null);
  const anchorRef = useRef<HTMLSpanElement>(null);
  const tipRef = useRef<HTMLDivElement>(null);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);

  const show = useCallback(() => {
    if (timer.current) clearTimeout(timer.current);
    timer.current = setTimeout(() => {
      const anchor = anchorRef.current;
      if (!anchor) return;
      const r = anchor.getBoundingClientRect();
      setPos({ left: r.left + r.width / 2, top: r.top });
    }, SHOW_DELAY_MS);
  }, []);

  const hide = useCallback(() => {
    if (timer.current) clearTimeout(timer.current);
    setPos(null);
  }, []);

  useEffect(() => {
    return () => {
      if (timer.current) clearTimeout(timer.current);
    };
  }, []);

  useEffect(() => {
    const tip = tipRef.current;
    const anchor = anchorRef.current;
    if (!tip || !anchor || !pos) return;
    const tr = tip.getBoundingClientRect();
    const ar = anchor.getBoundingClientRect();
    let left = ar.left + ar.width / 2 - tr.width / 2;
    left = Math.max(GAP, Math.min(left, window.innerWidth - tr.width - GAP));
    let top = ar.top - tr.height - GAP;
    if (top < GAP) top = ar.bottom + GAP;
    tip.style.left = `${left}px`;
    tip.style.top = `${top}px`;
    tip.style.visibility = "visible";
  }, [pos]);

  if (!content) return <>{children}</>;

  const child = isValidElement(children) ? (
    cloneElement(children as ReactElement<Record<string, unknown>>, {})
  ) : (
    <span>{children}</span>
  );

  return (
    <>
      <span
        ref={anchorRef}
        onMouseEnter={show}
        onMouseLeave={hide}
        onFocus={show}
        onBlur={hide}
        style={{ display: "inline-flex", minWidth: 0, ...style }}
      >
        {child}
      </span>
      {pos &&
        createPortal(
          <div
            ref={tipRef}
            className="tooltip"
            role="tooltip"
            style={{ left: pos.left, top: pos.top, visibility: "hidden" }}
          >
            {content}
          </div>,
          document.body,
        )}
    </>
  );
}
