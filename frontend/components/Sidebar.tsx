"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { useEffect, useState } from "react";
import { openCommandK } from "./CommandK";
import { LedgerHolder } from "./LedgerHolder";

const ICONS: Record<string, React.ReactNode> = {
  home: (
    <svg
      viewBox="0 0 16 16"
      width="16"
      height="16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.4"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path d="M2.5 6.5 8 2l5.5 4.5V13a1 1 0 0 1-1 1H9.8v-3.8H6.2V14H3.5a1 1 0 0 1-1-1Z" />
    </svg>
  ),
  tasks: (
    <svg
      viewBox="0 0 16 16"
      width="16"
      height="16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.4"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path d="M5.5 4h8M5.5 8h8M5.5 12h8" />
      <path d="M2 3.5l1 1L4.8 2.6M2 7.5l1 1L4.8 6.6M2 11.5l1 1 1.8-1.9" />
    </svg>
  ),
  queue: (
    <svg
      viewBox="0 0 16 16"
      width="16"
      height="16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.4"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path d="M3 4h10M3 8h10M3 12h6" />
      <circle cx="13" cy="12" r="1.3" />
    </svg>
  ),
  groups: (
    <svg
      viewBox="0 0 16 16"
      width="16"
      height="16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.4"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <rect x="5.5" y="2" width="8.5" height="5" rx="1.5" />
      <rect x="5.5" y="9" width="8.5" height="5" rx="1.5" />
      <path d="M2 2.5v8a1.5 1.5 0 0 0 1.5 1.5h2M2 5h3.5" />
    </svg>
  ),
  workflows: (
    <svg
      viewBox="0 0 16 16"
      width="16"
      height="16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.4"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <circle cx="3" cy="3" r="1.5" />
      <circle cx="3" cy="8" r="1.5" />
      <circle cx="3" cy="13" r="1.5" />
      <path d="M3 4.5v2M3 9.5v2M7 3h6M7 8h6M7 13h6" />
    </svg>
  ),
  findings: (
    <svg
      viewBox="0 0 16 16"
      width="16"
      height="16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.4"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <circle cx="7" cy="7" r="4.5" />
      <path d="m10.5 10.5 3 3M7 4.5v5M4.5 7h5" />
    </svg>
  ),
  chores: (
    <svg
      viewBox="0 0 16 16"
      width="16"
      height="16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.4"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path d="M8 4.5V8l2.5 1.5" />
      <circle cx="8" cy="8" r="6" />
    </svg>
  ),
  activity: (
    <svg
      viewBox="0 0 16 16"
      width="16"
      height="16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.4"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path d="M4 2.5v11" />
      <circle cx="4" cy="5" r="1.6" />
      <circle cx="4" cy="11" r="1.6" />
      <path d="M7 5h6.5M7 11h4.5" />
    </svg>
  ),
};

// Durable ledger nouns only: execution and orchestration surfaces belong to the
// tools that own them.
type NavItem = { href: string; label: string; icon: string };
type NavSection = { title?: string; items: NavItem[] };

const NAV: NavSection[] = [
  {
    items: [{ href: "/", label: "Home", icon: "home" }],
  },
  {
    items: [
      { href: "/tasks", label: "Tickets", icon: "tasks" },
      { href: "/groups", label: "Groups", icon: "groups" },
      { href: "/queue", label: "Queue", icon: "queue" },
      { href: "/workflows", label: "Workflows", icon: "workflows" },
    ],
  },
  { items: [{ href: "/findings", label: "Findings", icon: "findings" }] },
  { items: [{ href: "/chores", label: "Chores", icon: "chores" }] },
  { items: [{ href: "/activity", label: "Activity", icon: "activity" }] },
];

function Brand() {
  return (
    <Link href="/" className="brand">
      <svg
        className="brand-mark"
        viewBox="0 0 20 20"
        width="22"
        height="22"
        aria-hidden
      >
        <defs>
          <linearGradient id="wing-grad" x1="0" y1="0" x2="1" y2="1">
            <stop offset="0%" stopColor="#818cf8" />
            <stop offset="100%" stopColor="#22d3ee" />
          </linearGradient>
        </defs>
        <path
          d="M2 11.5C6 11 8.5 8.5 10 4c1 3 .5 5.5-.8 7.5 2.6-.8 4.9-.6 8.8 1-4.5 1-7.5 2.5-9.5 5-1.5-2.5-3.8-4.5-6.5-6Z"
          fill="url(#wing-grad)"
        />
      </svg>
      <span className="brand-text">
        bit<span>wing</span>
      </span>
    </Link>
  );
}

export function Sidebar() {
  const pathname = usePathname();
  const [open, setOpen] = useState(false);

  const isActive = (href: string) =>
    href === "/"
      ? pathname === "/"
      : pathname === href || pathname.startsWith(`${href}/`);

  useEffect(() => setOpen(false), [pathname]);

  const sections = NAV.map((section, i) => (
    <div className="side-section" key={section.title ?? `s${i}`}>
      {section.title && (
        <span className="side-section-title">{section.title}</span>
      )}
      {section.items.map((item) => (
        <Link
          key={item.href}
          href={item.href}
          className={`side-item ${isActive(item.href) ? "active" : ""}`}
        >
          <span className="side-icon">{ICONS[item.icon]}</span>
          <span className="side-label">{item.label}</span>
        </Link>
      ))}
    </div>
  ));

  return (
    <>
      <header className="topbar">
        <button
          className="burger"
          aria-label="Open navigation"
          onClick={() => setOpen(true)}
        >
          <svg
            viewBox="0 0 16 16"
            width="18"
            height="18"
            fill="none"
            stroke="currentColor"
            strokeWidth="1.6"
            strokeLinecap="round"
          >
            <path d="M2.5 4.5h11M2.5 8h11M2.5 11.5h11" />
          </svg>
        </button>
        <Brand />
        <div style={{ flex: 1 }} />
        <button
          className="side-search"
          onClick={openCommandK}
          aria-label="Search everything"
        >
          <kbd>⌘K</kbd>
        </button>
      </header>

      {open && (
        <div className="sidebar-backdrop" onClick={() => setOpen(false)} />
      )}

      <aside className={`sidebar ${open ? "open" : ""}`}>
        <Brand />
        <LedgerHolder />
        <button className="side-search" onClick={openCommandK}>
          <svg
            viewBox="0 0 16 16"
            width="14"
            height="14"
            fill="none"
            stroke="currentColor"
            strokeWidth="1.4"
            strokeLinecap="round"
          >
            <circle cx="7" cy="7" r="4.5" />
            <path d="m10.5 10.5 3 3" />
          </svg>
          <span>Search</span>
          <kbd>⌘K</kbd>
        </button>
        <nav className="side-nav">{sections}</nav>
        <div style={{ flex: 1 }} />
        <p className="side-foot">Durable work ledger</p>
      </aside>
    </>
  );
}
