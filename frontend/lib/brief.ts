import type { ActivityEntry } from "./api";

/** Shared by the activity log and the home briefing, so both read alike. */
export function summarizeEntry(e: ActivityEntry): string {
  if (e.source === "activity") return e.activity?.message ?? "";
  const ev = e.event;
  if (!ev) return e.kind;
  const t = e.ticket ?? "";
  switch (ev.kind) {
    case "group":
      return ev.to
        ? `${t} grouped into ${ev.to}`
        : `${t} left group ${ev.from ?? ""}`;
    default:
      return ev.kind;
  }
}
