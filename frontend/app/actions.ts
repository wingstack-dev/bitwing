"use server";

import { revalidatePath } from "next/cache";

import { apiFetch } from "@/lib/api";

const BASE_URL =
  process.env.NEXT_PUBLIC_API_BASE_URL ?? "http://localhost:3201";

export type AckAllResult = { acknowledged?: number; error?: string };

export async function ackAllAction(): Promise<AckAllResult> {
  try {
    const res = await apiFetch(`${BASE_URL}/api/work/acks`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ all: true }),
    });
    if (!res.ok) {
      const body = (await res.json().catch(() => null)) as {
        error?: string;
      } | null;
      return { error: body?.error ?? `request failed (${res.status})` };
    }
    const data = (await res.json()) as { acknowledged?: number };
    revalidatePath("/");
    revalidatePath("/tasks");
    return { acknowledged: data.acknowledged ?? 0 };
  } catch {
    return { error: "could not reach the bitwing API" };
  }
}
