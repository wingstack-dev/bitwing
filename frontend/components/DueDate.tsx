"use client";

import { Tooltip } from "./Tooltip";
import { overdueDay } from "@/lib/format";

/** Renders nothing when the ticket has no due date. */
export function DueDate({ iso }: { iso?: string | null }) {
  if (!iso) return null;
  const day = iso.slice(0, 10);
  const overdue = overdueDay(day);
  return (
    <Tooltip content={overdue ? `Overdue · was due ${day}` : `Due ${day}`}>
      <span
        className={overdue ? "due-overdue" : "meta"}
        suppressHydrationWarning
      >
        {day}
        {overdue ? " !" : ""}
      </span>
    </Tooltip>
  );
}
