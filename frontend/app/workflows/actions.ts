"use server";

import { revalidatePath } from "next/cache";
import { apiFetch, BASE_URL, getOwnerActor } from "@/lib/api";
import type {
  ChecklistDefinition,
  ChecklistDraft,
  ChecklistRun,
  ChecklistStart,
  ChecklistStepUpdate,
} from "@/lib/workflows";

export type WorkflowResult<T> = { data: T } | { error: string };
async function mutate<T>(
  method: string,
  path: string,
  body: Record<string, unknown>,
  attribute = false,
): Promise<WorkflowResult<T>> {
  try {
    const response = await apiFetch(`${BASE_URL}/api/work/${path}`, {
      method,
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(attribute ? { ...body, actor: await getOwnerActor() } : body),
    });
    if (!response.ok) {
      const failure = await response.json().catch(() => null);
      return {
        error: failure?.error ?? `Could not save changes (${response.status}).`,
      };
    }
    const data: T = await response.json();
    revalidatePath("/workflows", "layout");
    return { data };
  } catch {
    return {
      error: "Could not reach Bitwing. Your changes are still here; try again.",
    };
  }
}
export async function publishChecklistAction(
  definition: ChecklistDraft,
  expectedVersion: number,
) {
  return mutate<ChecklistDefinition>("POST", "workflow-definitions", {
    definition,
    expected_version: expectedVersion,
  });
}
export async function startChecklistAction(input: ChecklistStart) {
  return mutate<ChecklistRun>("POST", "workflow-runs", input, true);
}
export async function updateChecklistStepAction(
  id: string,
  key: string,
  input: ChecklistStepUpdate,
) {
  return mutate<ChecklistRun>(
    "PATCH",
    `workflow-runs/${encodeURIComponent(id)}/steps/${encodeURIComponent(key)}`,
    { ...input },
    true,
  );
}
export async function finishChecklistAction(id: string, note: string) {
  return mutate<ChecklistRun>(
    "POST",
    `workflow-runs/${encodeURIComponent(id)}/finish`,
    { note },
    true,
  );
}
export async function cancelChecklistAction(id: string, reason: string) {
  return mutate<ChecklistRun>(
    "POST",
    `workflow-runs/${encodeURIComponent(id)}/cancel`,
    { reason },
    true,
  );
}
