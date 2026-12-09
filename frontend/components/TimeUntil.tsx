"use client";

import { Tooltip } from "./Tooltip";
import { untilLabel, fullWhen } from "@/lib/format";
import { useRelativeClock } from "@/lib/clock";

/** A past or present time reads "now". */
export function TimeUntil({ iso }: { iso: string }) {
  useRelativeClock();

  return (
    <Tooltip content={fullWhen(iso)}>
      <span className="meta" suppressHydrationWarning>
        {untilLabel(iso)}
      </span>
    </Tooltip>
  );
}
