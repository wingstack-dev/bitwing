"use server";

import { revalidatePath } from "next/cache";

import { apiFetch } from "@/lib/api";

const BASE_URL =
  process.env.NEXT_PUBLIC_API_BASE_URL ?? "http://localhost:3201";

export type ActionResult = { error?: string };

function revalidateChore(name: string) {
  revalidatePath("/chores");
  revalidatePath(`/chores/${name}`);
}

async function callAPI(path: string, payload?: unknown): Promise<ActionResult> {
  try {
    const res = await apiFetch(`${BASE_URL}${path}`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: payload === undefined ? undefined : JSON.stringify(payload),
    });
    if (!res.ok) {
      const body = (await res.json().catch(() => null)) as {
        error?: string;
      } | null;
      return { error: body?.error ?? `request failed (${res.status})` };
    }
    return {};
  } catch {
    return { error: "could not reach the bitwing API" };
  }
}

export async function toggleChoreAction(
  name: string,
  enabled: boolean,
): Promise<ActionResult> {
  const result = await callAPI(
    `/api/work/chore-definitions/${encodeURIComponent(name)}/toggle`,
    { enabled },
  );
  if (!result.error) revalidateChore(name);
  return result;
}
