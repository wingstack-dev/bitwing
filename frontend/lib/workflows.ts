import { apiFetch, BASE_URL } from "./api";

export const STEP_STATUSES = [
  "pending",
  "in_progress",
  "blocked",
  "done",
  "skipped",
] as const;
export type StepStatus = (typeof STEP_STATUSES)[number];
export type RunStatus = "in_progress" | "done" | "cancelled";
export type ChecklistStep = {
  key: string;
  title: string;
  instructions: string;
  required: boolean;
};
export type ChecklistDefinition = {
  name: string;
  version: number;
  title: string;
  instructions?: string;
  steps: ChecklistStep[];
  created_at: string;
};
export type ChecklistDraft = Omit<ChecklistDefinition, "created_at">;
export type ChecklistRunStep = ChecklistStep & {
  status: StepStatus;
  evidence?: string;
  note?: string;
  actor?: string;
  revision: number;
  updated_at: string;
};
export type ChecklistEvent = {
  id: number;
  kind: string;
  step?: string;
  from?: string;
  to: string;
  evidence?: string;
  note?: string;
  actor?: string;
  created_at: string;
};
export type ChecklistRun = {
  id: string;
  name: string;
  version: number;
  title: string;
  context?: string;
  repo?: string;
  status: RunStatus;
  actor?: string;
  definition: ChecklistDefinition;
  steps: ChecklistRunStep[];
  events: ChecklistEvent[];
  started_at: string;
  updated_at: string;
  completed_at?: string;
};
export type ChecklistRunSummary = Omit<
  ChecklistRun,
  "definition" | "steps" | "events" | "context"
> & { required_done: number; required_total: number };
export type ChecklistRunPage = {
  runs: ChecklistRunSummary[];
  total: number;
  page: number;
  pages: number;
  limit: number;
};
export type ChecklistStepUpdate = {
  status: StepStatus;
  evidence: string;
  note: string;
  expected_revision: number;
  idempotency_key: string;
};
export type ChecklistStart = {
  name: string;
  version: number;
  title: string;
  context: string;
  repo: string;
  idempotency_key: string;
};

async function read<T>(path: string): Promise<T | null> {
  const response = await apiFetch(`${BASE_URL}/api/work/${path}`, {
    cache: "no-store",
  });
  if (response.status === 404) return null;
  if (!response.ok) throw new Error("Could not load workflows. Try again.");
  return response.json();
}

export async function getChecklistDefinitions(): Promise<
  ChecklistDefinition[]
> {
  return (await read<ChecklistDefinition[]>("workflow-definitions")) ?? [];
}
export function getChecklistDefinition(name: string, version = 0) {
  return read<ChecklistDefinition>(
    `workflow-definitions/${encodeURIComponent(name)}?version=${version}`,
  );
}
export function getChecklistRun(id: string) {
  return read<ChecklistRun>(`workflow-runs/${encodeURIComponent(id)}`);
}
export async function getChecklistRuns(
  params: URLSearchParams,
): Promise<ChecklistRunPage> {
  return (
    (await read<ChecklistRunPage>(`workflow-runs?${params}`)) ?? {
      runs: [],
      total: 0,
      page: 1,
      pages: 1,
      limit: 50,
    }
  );
}
