"use client";

import { useCallback, useEffect, useState } from "react";
import { createPortal } from "react-dom";

import { createGroupAction } from "@/app/groups/actions";
import {
  groupCreatePayload,
  groupDraftReady,
  type GroupDraft,
} from "@/lib/groupDraft";
import { toast } from "./Toasts";

const EMPTY: GroupDraft = {
  title: "",
  description: "",
  repo: "",
  parent: "",
  labels: "",
};

/**
 * The dashboard half of `bitwing group create`: the same fields, same defaults.
 * parent seeds the form for a page that already knows which group it belongs
 * under.
 */
export function NewGroupForm({
  parent = "",
  onCancel,
  onCreated,
}: {
  parent?: string;
  onCancel: () => void;
  onCreated: (key: string) => void;
}) {
  const [draft, setDraft] = useState<GroupDraft>({ ...EMPTY, parent });
  const [busy, setBusy] = useState(false);

  // A submitted create cannot be recalled, so every way out is closed while one
  // is in flight rather than leaving the reader on a page they tried to abort.
  const dismiss = useCallback(() => {
    if (!busy) onCancel();
  }, [busy, onCancel]);

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.stopPropagation();
        dismiss();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [dismiss]);

  const field = (key: keyof GroupDraft) => ({
    value: draft[key],
    onChange: (event: { target: { value: string } }) =>
      setDraft((current) => ({ ...current, [key]: event.target.value })),
  });

  const canSubmit = groupDraftReady(draft) && !busy;

  const submit = async () => {
    if (!canSubmit) return;
    setBusy(true);
    const result = await createGroupAction(groupCreatePayload(draft));
    setBusy(false);
    if (result.error) {
      toast(result.error, "error");
      return;
    }
    toast(`${result.id ?? "group"} created`, "success");
    onCreated(result.id ?? "");
  };

  return createPortal(
    <div className="editor-overlay" onClick={dismiss}>
      <div
        className="card"
        role="dialog"
        aria-modal="true"
        aria-labelledby="new-group-heading"
        style={{ maxWidth: 680, width: "100%", margin: "auto" }}
        onClick={(event) => event.stopPropagation()}
      >
        <h2 id="new-group-heading" style={{ margin: 0 }}>
          New group
        </h2>

        <label
          className="meta"
          htmlFor="new-group-title"
          style={{ marginTop: 12, display: "block" }}
        >
          title
        </label>
        <input
          id="new-group-title"
          className="field-input wide"
          placeholder="What the group collects"
          autoFocus
          {...field("title")}
        />

        <label
          className="meta"
          htmlFor="new-group-description"
          style={{ marginTop: 12, display: "block" }}
        >
          description
        </label>
        <textarea
          id="new-group-description"
          className="body-input"
          style={{ minHeight: 120 }}
          placeholder="optional · the outcome and how it finishes"
          {...field("description")}
        />

        <div
          style={{ display: "flex", gap: 12, marginTop: 12, flexWrap: "wrap" }}
        >
          <div>
            <label
              className="meta"
              htmlFor="new-group-parent"
              style={{ display: "block" }}
            >
              parent
            </label>
            <input
              id="new-group-parent"
              className="field-input"
              placeholder="optional · G-2"
              {...field("parent")}
            />
          </div>
          <div>
            <label
              className="meta"
              htmlFor="new-group-repo"
              style={{ display: "block" }}
            >
              repo
            </label>
            <input
              id="new-group-repo"
              className="field-input"
              placeholder="optional · inherited from the parent"
              {...field("repo")}
            />
          </div>
        </div>

        <label
          className="meta"
          htmlFor="new-group-labels"
          style={{ marginTop: 12, display: "block" }}
        >
          labels - space or comma separated
        </label>
        <input
          id="new-group-labels"
          className="field-input wide"
          placeholder="optional · perf gates"
          {...field("labels")}
        />

        <div
          className="btn-row"
          style={{ marginTop: 16, justifyContent: "flex-end" }}
        >
          <button className="btn-secondary" onClick={dismiss} disabled={busy}>
            Cancel
          </button>
          <button onClick={submit} disabled={!canSubmit}>
            {busy ? "Saving…" : "Create"}
          </button>
        </div>
      </div>
    </div>,
    document.body,
  );
}
