"use server";

import { revalidatePath } from "next/cache";

import { apiFetch, getOwnerActor, type Finding } from "@/lib/api";

const BASE_URL =
  process.env.NEXT_PUBLIC_API_BASE_URL ?? "http://localhost:3201";

export type FindingInput = {
  kind: string;
  message: string;
  severity?: string;
  repo?: string;
  ticket?: string;
  labels?: string[];
};

export async function recordFindingAction(
  input: FindingInput,
): Promise<{ id?: number; error?: string }> {
  try {
    const res = await apiFetch(`${BASE_URL}/api/work/findings`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ ...input, actor: await getOwnerActor() }),
    });
    if (!res.ok) {
      const body = (await res.json().catch(() => null)) as {
        error?: string;
      } | null;
      return { error: body?.error ?? `request failed (${res.status})` };
    }
    const data = (await res.json()) as { id?: number };
    revalidatePath("/findings");
    return { id: data.id };
  } catch {
    return { error: "could not reach the bitwing API" };
  }
}

export async function promoteFindingAction(
  id: number,
  priority?: string,
  repo?: string,
  force?: boolean,
): Promise<{ ticket?: string; finding?: Finding; error?: string }> {
  try {
    const res = await apiFetch(`${BASE_URL}/api/work/findings/${id}/promote`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        priority: priority ?? "",
        repo: repo ?? "",
        force: force ?? false,
      }),
    });
    if (!res.ok) {
      const body = (await res.json().catch(() => null)) as {
        error?: string;
      } | null;
      return { error: body?.error ?? `request failed (${res.status})` };
    }
    const data = (await res.json()) as {
      finding?: Finding;
      ticket?: { id?: string };
    };
    revalidatePath("/findings");
    return { ticket: data.ticket?.id, finding: data.finding };
  } catch {
    return { error: "could not reach the bitwing API" };
  }
}

export async function dismissFindingAction(
  id: number,
  reason: string,
): Promise<{ finding?: Finding; error?: string }> {
  try {
    const res = await apiFetch(`${BASE_URL}/api/work/findings/${id}/dismiss`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ reason }),
    });
    if (!res.ok) {
      const body = (await res.json().catch(() => null)) as {
        error?: string;
      } | null;
      return { error: body?.error ?? `request failed (${res.status})` };
    }
    const finding = (await res.json()) as Finding;
    revalidatePath("/findings");
    return { finding };
  } catch {
    return { error: "could not reach the bitwing API" };
  }
}
