"use server";
import { revalidatePath } from "next/cache";
import { apiFetch, BASE_URL, getOwnerActor } from "@/lib/api";
import type { SnoozeRecord } from "@/lib/snooze";
export async function snoozeAction(
  kind: "ticket" | "group",
  key: string,
  until: string | null,
): Promise<{ data: SnoozeRecord } | { error: string }> {
  try {
    const response = await apiFetch(
      `${BASE_URL}/api/work/${kind === "ticket" ? "tickets" : "groups"}/${encodeURIComponent(key)}/snooze`,
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ until, actor: await getOwnerActor() }),
      },
    );
    if (!response.ok) {
      const body = await response.json().catch(() => null);
      return {
        error: body?.error ?? `Could not update snooze (${response.status}).`,
      };
    }
    const data: SnoozeRecord = await response.json();
    revalidatePath("/", "layout");
    return { data };
  } catch {
    return {
      error: "Could not reach Bitwing. Your date is still here; try again.",
    };
  }
}
