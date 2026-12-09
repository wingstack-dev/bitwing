"use server";

import { revalidatePath } from "next/cache";

import { apiFetch } from "@/lib/api";
import type { GroupCreatePayload } from "@/lib/groupDraft";

const BASE_URL =
  process.env.NEXT_PUBLIC_API_BASE_URL ?? "http://localhost:3201";

export type ActionResult = { error?: string };

/** A write's response body, for the callers that need what was created. */
export type ActionResultWith<T> = ActionResult & { data?: T };

function revalidateGroup(key: string) {
  revalidatePath("/");
  revalidatePath("/groups");
  revalidatePath(`/groups/${key}`);
  revalidatePath("/tasks");
}

async function callAPI<T = unknown>(
  method: string,
  path: string,
  payload: unknown,
): Promise<ActionResultWith<T>> {
  try {
    const res = await apiFetch(`${BASE_URL}${path}`, {
      method,
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });
    const body = (await res.json().catch(() => null)) as
      | (T & { error?: string })
      | null;
    if (!res.ok) {
      return { error: body?.error ?? `request failed (${res.status})` };
    }
    return { data: body ?? undefined };
  } catch {
    return { error: "could not reach the bitwing API" };
  }
}

/** Returns the new group's key, so a caller can send the reader straight to it. */
export async function createGroupAction(
  fields: GroupCreatePayload,
): Promise<{ id?: string; error?: string }> {
  const result = await callAPI<{ id?: string }>(
    "POST",
    "/api/work/groups",
    fields,
  );
  if (result.error) return { error: result.error };
  const key = result.data?.id ?? "";
  revalidateGroup(key);
  // A new child changes what its parent's page lists.
  if (fields.parent) revalidatePath(`/groups/${fields.parent}`);
  return { id: key };
}

export type GroupFields = {
  status?: "triage" | "ready" | "in_flight" | "done" | "cancelled";
  title?: string;
  description?: string;
  repo?: string;
  /** labels replaces the whole set when present. */
  labels?: string[];
};

/** Absent fields stay unchanged. */
export async function updateGroupAction(
  key: string,
  fields: GroupFields,
): Promise<ActionResult> {
  const result = await callAPI("PATCH", `/api/work/groups/${key}`, fields);
  if (!result.error) revalidateGroup(key);
  return result;
}

export async function updateGroupTicketsAction(
  key: string,
  add: string[],
  remove: string[],
): Promise<ActionResult> {
  const result = await callAPI("POST", `/api/work/groups/${key}/tickets`, {
    add,
    remove,
  });
  if (!result.error) revalidateGroup(key);
  return result;
}
