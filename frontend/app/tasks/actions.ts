"use server";

import { revalidatePath } from "next/cache";

import { apiFetch, getOwnerActor } from "@/lib/api";

const BASE_URL =
  process.env.NEXT_PUBLIC_API_BASE_URL ?? "http://localhost:3201";

export type ActionResult = { error?: string };

function revalidateTicket(key: string) {
  revalidatePath("/");
  revalidatePath("/tasks");
  revalidatePath("/queue");
  revalidatePath(`/tasks/${key}`);
}

async function callAPI(
  method: string,
  path: string,
  payload: Record<string, unknown> | null,
  attribution?: "actor" | "authorization",
): Promise<ActionResult> {
  try {
    const headers: Record<string, string> = {
      "Content-Type": "application/json",
    };
    if (attribution) {
      const actor = await getOwnerActor();
      if (attribution === "actor") headers["X-Bitwing-Actor"] = actor;
      else payload = { ...payload, authorized_by: actor };
    }
    const res = await apiFetch(`${BASE_URL}${path}`, {
      method,
      headers,
      body: JSON.stringify(payload),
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

export type TicketFields = {
  title?: string;
  body?: string;
  status?: string;
  priority?: string;
  effort?: string;
  repo?: string;
  group?: string;
  rank?: number;
  defer_reason?: string;
  due_at?: string;
  acknowledged?: boolean;
};

export type TicketCreateFields = {
  title: string;
  body?: string;
  status?: string;
  priority?: string;
  effort?: string;
  repo?: string;
  labels?: string[];
  due_at?: string;
};

/** Subject to the server's body-section gate: a non-blank body must carry
 * Summary, What and Why. */
export async function createTicketAction(
  fields: TicketCreateFields,
): Promise<{ id?: string; error?: string }> {
  try {
    const res = await apiFetch(`${BASE_URL}/api/work/tickets`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(fields),
    });
    if (!res.ok) {
      const body = (await res.json().catch(() => null)) as {
        error?: string;
      } | null;
      return { error: body?.error ?? `request failed (${res.status})` };
    }
    const data = (await res.json()) as { id?: string };
    revalidatePath("/");
    revalidatePath("/tasks");
    revalidatePath("/queue");
    return { id: data.id };
  } catch {
    return { error: "could not reach the bitwing API" };
  }
}

export async function updateTicketAction(
  key: string,
  fields: TicketFields,
): Promise<ActionResult> {
  // authorized_by is inert server-side without a status change, so it rides
  // only status patches.
  const result = await callAPI(
    "PATCH", `/api/work/tickets/${key}`, fields,
    fields.status ? "authorization" : undefined,
  );
  if (!result.error) revalidateTicket(key);
  return result;
}

/** An empty reason clears the mark. Deferring clears any rank; the two are
 * mutually exclusive triage outcomes. */
export async function deferTicketAction(
  key: string,
  reason: string,
): Promise<ActionResult> {
  return updateTicketAction(key, { defer_reason: reason });
}

export async function resolveEscalationAction(
  key: string,
  answer: string,
): Promise<ActionResult> {
  const result = await callAPI(
    "POST",
    `/api/work/tickets/${key}/escalation/resolve`,
    { answer },
  );
  if (!result.error) revalidateTicket(key);
  return result;
}

export async function handOffEscalationAction(
  key: string,
  to: string,
  tried: string,
): Promise<ActionResult> {
  const result = await callAPI(
    "POST",
    `/api/work/tickets/${key}/escalation/handoff`,
    { to, tried },
    "actor",
  );
  if (!result.error) revalidateTicket(key);
  return result;
}

export async function optOutDeliveryContractAction(
  key: string,
  repository: string,
  reason: string,
): Promise<ActionResult> {
  const result = await callAPI(
    "POST",
    `/api/work/tickets/${key}/delivery-contract/opt-outs`,
    { repository, reason },
    "actor",
  );
  if (!result.error) revalidateTicket(key);
  return result;
}

/** Also clears a standing opt-out. No repository means pin every matching one. */
export async function pinDeliveryContractsAction(
  key: string,
  repository?: string,
): Promise<ActionResult> {
  const result = await callAPI(
    "POST",
    `/api/work/tickets/${key}/delivery-contract/pins`,
    repository ? { repository } : {},
    "actor",
  );
  if (!result.error) revalidateTicket(key);
  return result;
}

export async function ackTicketAction(key: string): Promise<ActionResult> {
  return updateTicketAction(key, { acknowledged: true });
}

export async function addCommentAction(
  key: string,
  author: string,
  body: string,
): Promise<ActionResult> {
  const result = await callAPI("POST", `/api/work/tickets/${key}/comments`, {
    author,
    body,
  });
  if (!result.error) revalidateTicket(key);
  return result;
}

export async function linkTicketAction(
  key: string,
  target: string,
  type: "blocks" | "relates",
): Promise<ActionResult> {
  const result = await callAPI("POST", `/api/work/tickets/${key}/links`, {
    target,
    type,
  });
  if (!result.error) revalidateTicket(key);
  return result;
}

export async function unlinkTicketAction(
  key: string,
  target: string,
  type: "blocks" | "relates",
): Promise<ActionResult> {
  const params = new URLSearchParams({ target, type });
  const result = await callAPI(
    "DELETE",
    `/api/work/tickets/${key}/links?${params}`,
    null,
  );
  if (!result.error) revalidateTicket(key);
  return result;
}

export async function closeAsDuplicateAction(
  key: string,
  target: string,
): Promise<ActionResult> {
  const result = await callAPI("POST", `/api/work/tickets/${key}/close`, {
    duplicate_of: target,
  });
  if (!result.error) revalidateTicket(key);
  return result;
}

export async function updateLabelsAction(
  key: string,
  add: string[],
  remove: string[],
): Promise<ActionResult> {
  const result = await callAPI("POST", `/api/work/tickets/${key}/labels`, {
    add,
    remove,
  });
  if (!result.error) revalidateTicket(key);
  return result;
}
