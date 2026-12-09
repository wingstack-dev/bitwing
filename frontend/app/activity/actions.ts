"use server";

import { revalidatePath } from "next/cache";

import { apiFetch } from "@/lib/api";

const BASE_URL =
  process.env.NEXT_PUBLIC_API_BASE_URL ?? "http://localhost:3201";

export type ActivityInput = {
  message: string;
  kind?: string;
  ticket?: string;
};

export async function recordActivityAction(
  input: ActivityInput,
): Promise<{ id?: string; error?: string }> {
  try {
    const res = await apiFetch(`${BASE_URL}/api/work/activity`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(input),
    });
    if (!res.ok) {
      const body = (await res.json().catch(() => null)) as {
        error?: string;
      } | null;
      return { error: body?.error ?? `request failed (${res.status})` };
    }
    const data = (await res.json()) as { id?: string };
    revalidatePath("/activity");
    return { id: data.id };
  } catch {
    return { error: "could not reach the bitwing API" };
  }
}
