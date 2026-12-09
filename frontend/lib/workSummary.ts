import type { WorkSummary } from "./api.ts";

// The server resolves custom terminal metadata; clients must not reinterpret
// custom state names as lifecycle facts.
export function homeOpenCount(summary: Pick<WorkSummary, "open">): number {
  return summary.open;
}
