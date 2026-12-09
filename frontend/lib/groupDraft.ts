/**
 * The raw strings a new-group form holds, before any of them are normalised.
 * Every field is a string, which is what lets one change handler serve them all.
 */
export type GroupDraft = Record<
  "title" | "description" | "repo" | "parent" | "labels",
  string
>;

export type GroupCreatePayload = {
  title: string;
  description?: string;
  repo?: string;
  parent?: string;
  labels?: string[];
};

/** Reports whether the draft carries the one field the server requires. */
export function groupDraftReady(draft: GroupDraft): boolean {
  return draft.title.trim() !== "";
}

/**
 * Normalises a draft into the create payload, carrying the optional fields
 * `bitwing group create` takes. An untouched field is left out of the payload so
 * a reader of the request sees only what the operator filled in.
 */
export function groupCreatePayload(draft: GroupDraft): GroupCreatePayload {
  const payload: GroupCreatePayload = { title: draft.title.trim() };
  const description = draft.description.trim();
  if (description) payload.description = description;
  const repo = draft.repo.trim();
  if (repo) payload.repo = repo;
  const parent = draft.parent.trim();
  if (parent) payload.parent = parent;
  const labels = draft.labels
    .split(/[\s,]+/)
    .map((label) => label.trim())
    .filter(Boolean);
  if (labels.length) payload.labels = labels;
  return payload;
}
