"use client";

import { Tooltip } from "./Tooltip";
import { agoLabel, fullWhen } from "@/lib/format";
import { useRelativeClock } from "@/lib/clock";

export function TimeAgo({ iso }: { iso: string }) {
  useRelativeClock();

  return (
    <Tooltip content={fullWhen(iso)}>
      <span className="meta" suppressHydrationWarning>
        {agoLabel(iso)}
      </span>
    </Tooltip>
  );
}
