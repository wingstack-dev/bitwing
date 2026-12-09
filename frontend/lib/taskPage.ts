import type { Ticket } from "./api.ts";

export const TASK_FACETS = [
  { key: "status", label: "STATUS" },
  { key: "priority", label: "PRIORITY" },
  { key: "effort", label: "EFFORT" },
  { key: "turn", label: "TURN" },
  { key: "group", label: "GROUP" },
  { key: "repo", label: "REPO" },
  { key: "label", label: "LABEL" },
  { key: "ack", label: "ACKNOWLEDGED" },
] as const;

export type TaskFacetKey = (typeof TASK_FACETS)[number]["key"];

export const TASK_STATUS_ORDER = [
  "triage",
  "ready",
  "in_flight",
  "done",
  "cancelled",
];

export const TASK_PAGE_SIZE = 50;

export type TaskPage = {
  tickets: Ticket[];
  facets: {
    key: TaskFacetKey;
    label: string;
    options: { value: string; count: number }[];
  }[];
  total: number;
  matched: number;
  page: number;
  pages: number;
  groupCounts: Record<string, number>;
  limit: number;
  snapshot: number;
};

export function taskDayStart(now = new Date()): string {
  const start = new Date(now);
  start.setHours(0, 0, 0, 0);
  return start.toISOString();
}
