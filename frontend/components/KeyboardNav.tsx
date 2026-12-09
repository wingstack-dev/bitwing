"use client";

import { useEffect, useRef, useState } from "react";

const STEP = 96;
const FOCUSABLE =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

function isTypingTarget(el: EventTarget | null): boolean {
  if (!(el instanceof HTMLElement)) return false;
  const tag = el.tagName;
  return (
    tag === "INPUT" ||
    tag === "TEXTAREA" ||
    tag === "SELECT" ||
    el.isContentEditable
  );
}

function isVisible(el: HTMLElement): boolean {
  const rect = el.getBoundingClientRect();
  if (rect.width === 0 && rect.height === 0) return false;
  const style = getComputedStyle(el);
  return style.visibility !== "hidden" && style.display !== "none";
}

function focusables(root: Element | null): HTMLElement[] {
  if (!root) return [];
  return Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(
    isVisible,
  );
}

function scrollableAncestor(el: HTMLElement | null): HTMLElement | null {
  let cur = el;
  while (cur && cur !== document.body) {
    const oy = getComputedStyle(cur).overflowY;
    if (
      (oy === "auto" || oy === "scroll") &&
      cur.scrollHeight > cur.clientHeight
    ) {
      return cur;
    }
    cur = cur.parentElement;
  }
  return null;
}

/** Honors prefers-reduced-motion: instant when reduced. */
function scrollBehavior(): ScrollBehavior {
  if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) {
    return "auto";
  }
  return "smooth";
}

function scrollBy(el: HTMLElement | null, top: number) {
  const behavior = scrollBehavior();
  if (el) el.scrollBy({ top, behavior });
  else window.scrollBy({ top, behavior });
}

const BINDINGS: Array<[string, string]> = [
  ["j  /  ↓", "Next item"],
  ["k  /  ↑", "Previous item"],
  ["h / ←", "Focus ticket list (otherwise sidebar)"],
  ["l / →", "Focus ticket details (otherwise content)"],
  ["Enter", "Toggle selected ticket"],
  ["Esc", "Close ticket details"],
  ["g g", "Jump to top"],
  ["G", "Jump to bottom"],
  ["Tab  /  ⇧Tab", "Focus traversal"],
  ["⌘K  /  Ctrl K", "Search everything"],
  ["?", "Toggle this help"],
];

/**
 * App-wide keyboard navigation: vim and arrow keys move focus, "?" toggles help.
 * Defers to inputs, modifier chords, and open modals.
 */
export function KeyboardNav() {
  const lastG = useRef(0);
  const [helpOpen, setHelpOpen] = useState(false);

  useEffect(() => {
    const moveFocus = (dir: 1 | -1) => {
      const main = document.querySelector(".app-main");
      const items = focusables(main);
      const active = document.activeElement as HTMLElement | null;
      if (items.length === 0) {
        scrollBy(scrollableAncestor(active), dir * STEP);
        return;
      }
      const idx = active ? items.indexOf(active) : -1;
      let next = idx === -1 ? (dir === 1 ? 0 : items.length - 1) : idx + dir;
      if (next < 0 || next >= items.length) {
        scrollBy(scrollableAncestor(active), dir * STEP);
        return;
      }
      const target = items[next];
      target.focus({ preventScroll: true });
      target.scrollIntoView({ block: "nearest", behavior: scrollBehavior() });
    };

    const focusPane = (selector: string) => {
      const items = focusables(document.querySelector(selector));
      const active = document.activeElement as HTMLElement | null;
      const inPane = items.find((el) => el === active);
      const target = inPane ?? items[0];
      target?.focus();
      target?.scrollIntoView({ block: "nearest" });
    };

    const jump = (toBottom: boolean) => {
      const active = document.activeElement;
      const workspacePane =
        active?.closest<HTMLElement>(
          ".ticket-workspace-list, .ticket-workspace-detail",
        ) ??
        Array.from(
          document.querySelectorAll<HTMLElement>(
            ".ticket-workspace-list, .ticket-workspace-detail",
          ),
        ).find(isVisible);
      const items = focusables(
        workspacePane ?? document.querySelector(".app-main"),
      );
      const target = toBottom ? items[items.length - 1] : items[0];
      if (workspacePane) {
        workspacePane.scrollTo({
          top: toBottom ? workspacePane.scrollHeight : 0,
          behavior: scrollBehavior(),
        });
        (target ?? workspacePane).focus({ preventScroll: true });
      } else {
        window.scrollTo({
          top: toBottom ? document.body.scrollHeight : 0,
          behavior: scrollBehavior(),
        });
        target?.focus({ preventScroll: true });
      }
    };

    const onKey = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      if (isTypingTarget(e.target)) return;

      if (helpOpen) {
        if (e.key === "Escape" || e.key === "?") {
          e.preventDefault();
          setHelpOpen(false);
        }
        return;
      }
      if (
        document.querySelector(
          ".cmdk-backdrop, .editor-overlay, [role=dialog], .value-menu, .facet-menu",
        )
      )
        return;
      if (e.defaultPrevented) return;
      if (
        document.querySelector(".ticket-workspace") &&
        [
          "j",
          "k",
          "h",
          "l",
          "ArrowDown",
          "ArrowUp",
          "ArrowLeft",
          "ArrowRight",
          "Enter",
          "Escape",
        ].includes(e.key)
      )
        return;

      switch (e.key) {
        case "?":
          e.preventDefault();
          setHelpOpen(true);
          return;
        case "j":
        case "ArrowDown":
          e.preventDefault();
          moveFocus(1);
          break;
        case "k":
        case "ArrowUp":
          e.preventDefault();
          moveFocus(-1);
          break;
        case "h":
          e.preventDefault();
          focusPane(".side-nav");
          break;
        case "l":
          e.preventDefault();
          focusPane(".app-main");
          break;
        case "G":
          e.preventDefault();
          jump(true);
          break;
        case "g": {
          const now = e.timeStamp;
          if (now - lastG.current < 600) {
            e.preventDefault();
            jump(false);
            lastG.current = 0;
          } else {
            lastG.current = now;
          }
          break;
        }
      }
    };

    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [helpOpen]);

  if (!helpOpen) return null;

  return (
    <div className="cmdk-backdrop" onMouseDown={() => setHelpOpen(false)}>
      <div className="kbd-help" onMouseDown={(e) => e.stopPropagation()}>
        <h3>Keyboard shortcuts</h3>
        <dl className="kbd-help-list">
          {BINDINGS.map(([keys, label]) => (
            <div key={keys} className="kbd-help-row">
              <dt>
                <kbd>{keys}</kbd>
              </dt>
              <dd>{label}</dd>
            </div>
          ))}
        </dl>
      </div>
    </div>
  );
}
