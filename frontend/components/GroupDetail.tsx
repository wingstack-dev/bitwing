"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useState, useTransition } from "react";
import type { GroupNode, Ticket } from "@/lib/api";
import {
  updateGroupAction,
  updateGroupTicketsAction,
  type GroupFields,
} from "@/app/groups/actions";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { NewGroupForm } from "./NewGroupForm";
import { Tooltip } from "./Tooltip";
import { TimeAgo } from "./TimeAgo";
import { SnoozeBadge, SnoozeControls } from "./Snooze";
import { toast } from "./Toasts";

function TicketRow({
  ticket,
  pending,
  onRemove,
}: {
  ticket: Ticket;
  pending: boolean;
  onRemove: (key: string) => void;
}) {
  return (
    <div className="triage-item" style={{ display: "flex", gap: 8 }}>
      <Link
        href={`/tasks/${ticket.id}`}
        style={{ display: "flex", gap: 8, alignItems: "center", flex: 1 }}
      >
        <span className="key">{ticket.id}</span>
        <span className={`pri ${ticket.priority}`}>{ticket.priority}</span>
        <span className={`badge ${ticket.status}`}>
          {ticket.status.replace("_", " ")}
        </span>
        <span className="title" style={{ flex: 1 }}>
          {ticket.title}
        </span>
        <SnoozeBadge record={ticket} />
        <span
          className="ticket-activity"
          data-activity-at={ticket.last_activity_at ?? ticket.updated_at}
        >
          <TimeAgo iso={ticket.last_activity_at ?? ticket.updated_at} />
        </span>
      </Link>
      <Tooltip content={`Remove ${ticket.id} from this group`}>
        <button
          className="facet-btn"
          aria-label={`Remove ${ticket.id} from this group`}
          disabled={pending}
          onClick={() => onRemove(ticket.id)}
        >
          remove
        </button>
      </Tooltip>
    </div>
  );
}

const GROUP_STATUSES = [
  "triage",
  "ready",
  "in_flight",
  "done",
  "cancelled",
] as const;
const TICKET_STATUSES = [
  "in_flight",
  "blocked",
  "ready",
  "triage",
  "done",
  "cancelled",
];
const SECTION_STORAGE_KEY = "bitwing:group-ticket-sections";

export function GroupDetail({ group }: { group: GroupNode }) {
  const router = useRouter();
  const [pending, startTransition] = useTransition();
  const [editing, setEditing] = useState(false);
  const [title, setTitle] = useState(group.title);
  const [description, setDescription] = useState(group.description ?? "");
  const [repo, setRepo] = useState(group.repo ?? "");
  const [labels, setLabels] = useState((group.labels ?? []).join(", "));
  const [newTicket, setNewTicket] = useState("");
  const [creatingChild, setCreatingChild] = useState(false);
  const [error, setError] = useState("");
  const [sections, setSections] = useState<Record<string, boolean>>({});
  const [sectionsLoaded, setSectionsLoaded] = useState(false);

  useEffect(() => {
    try {
      const stored: unknown = JSON.parse(
        localStorage.getItem(SECTION_STORAGE_KEY) ?? "{}",
      );
      if (stored && typeof stored === "object" && !Array.isArray(stored)) {
        setSections(
          Object.fromEntries(
            Object.entries(stored).filter(
              ([, value]) => typeof value === "boolean",
            ),
          ),
        );
      }
    } catch {}
    setSectionsLoaded(true);
  }, []);

  const run = (
    fn: () => Promise<{ error?: string }>,
    success: string,
    onSuccess?: () => void,
  ) => {
    setError("");
    startTransition(async () => {
      try {
        const result = await fn();
        if (result.error) {
          setError(result.error);
          toast(result.error, "error");
          return;
        }
        onSuccess?.();
        toast(success, "success");
        router.refresh();
      } catch {
        setError("Could not save changes. Try again.");
      }
    });
  };

  const startEditing = () => {
    setTitle(group.title);
    setDescription(group.description ?? "");
    setRepo(group.repo ?? "");
    setLabels((group.labels ?? []).join(", "));
    setError("");
    setEditing(true);
  };

  const save = () => {
    const fields: GroupFields = {
      title: title.trim(),
      description,
      repo: repo.trim(),
      labels: [
        ...new Set(
          labels
            .split(",")
            .map((label) => label.trim())
            .filter(Boolean),
        ),
      ],
    };
    run(
      () => updateGroupAction(group.id, fields),
      "Group saved",
      () => setEditing(false),
    );
  };

  const ticketStatuses = [
    ...new Set((group.tickets ?? []).map((ticket) => ticket.status)),
  ].sort((a, b) => {
    const rank = (status: string) => {
      const index = TICKET_STATUSES.indexOf(status);
      return index === -1 ? TICKET_STATUSES.length : index;
    };
    return rank(a) - rank(b) || a.localeCompare(b);
  });

  const toggleSection = (status: string, open: boolean) => {
    setSections((current) => {
      const next = { ...current, [status]: open };
      try {
        localStorage.setItem(SECTION_STORAGE_KEY, JSON.stringify(next));
      } catch {}
      return next;
    });
  };

  return (
    <div className="fade-up" aria-busy={pending}>
      {creatingChild && (
        <NewGroupForm
          parent={group.id}
          onCancel={() => setCreatingChild(false)}
          onCreated={(key) => {
            setCreatingChild(false);
            if (key) router.push(`/groups/${key}`);
            else router.refresh();
          }}
        />
      )}
      <p className="meta" style={{ marginBottom: 12 }}>
        <Link href="/groups">← groups</Link>
      </p>
      <div
        style={{
          display: "flex",
          alignItems: "center",
          gap: 12,
          marginBottom: 12,
          flexWrap: "wrap",
        }}
      >
        <button
          className="btn-ghost mono"
          aria-label={`Copy ${group.id}`}
          onClick={() => {
            void navigator.clipboard.writeText(group.id).then(
              () => toast("Copied to clipboard", "success"),
              () => toast("Could not copy group key", "error"),
            );
          }}
        >
          {group.id}
        </button>
        <Tooltip content="Derived from the group's tickets and children">
          <span className={`badge ${group.complete ? "done" : "in_flight"}`}>
            {group.complete ? "complete" : "incomplete"}
          </span>
        </Tooltip>
        {group.parent && (
          <Link href={`/groups/${group.parent}`} className="meta mono">
            in {group.parent}
          </Link>
        )}
        <div style={{ display: "flex", gap: 8, marginLeft: "auto" }}>
          {!editing && (
            <Tooltip content="Create a group nested under this one">
              <button
                className="btn-secondary"
                disabled={pending}
                onClick={() => setCreatingChild(true)}
              >
                New child group
              </button>
            </Tooltip>
          )}
          {!editing && (
            <button
              className="btn-secondary"
              disabled={pending}
              onClick={startEditing}
            >
              Edit group
            </button>
          )}
          <select
            aria-label="Group status"
            className="field-input"
            value={group.status}
            disabled={pending || editing}
            onChange={(event) => {
              const status = GROUP_STATUSES.find(
                (status) => status === event.target.value,
              );
              if (status)
                run(
                  () => updateGroupAction(group.id, { status }),
                  "Group status updated",
                );
            }}
          >
            {GROUP_STATUSES.map((status) => (
              <option key={status} value={status}>
                {status.replaceAll("_", " ")}
              </option>
            ))}
          </select>
        </div>
      </div>
      {error && (
        <p role="alert" className="error">
          {error}
        </p>
      )}
      {editing ? (
        <form
          id="group-edit"
          onSubmit={(event) => {
            event.preventDefault();
            save();
          }}
          style={{ marginBottom: 20 }}
        >
          <label htmlFor="group-title" className="meta">
            Title
          </label>
          <input
            id="group-title"
            className="title-input"
            value={title}
            required
            autoFocus
            disabled={pending}
            onChange={(event) => setTitle(event.target.value)}
          />
          <div style={{ display: "flex", gap: 8, marginTop: 12 }}>
            <button disabled={pending || !title.trim()} type="submit">
              {pending ? "Saving…" : "Save changes"}
            </button>
            <button
              className="btn-secondary"
              type="button"
              disabled={pending}
              onClick={() => {
                setEditing(false);
                setError("");
              }}
            >
              Cancel
            </button>
          </div>
        </form>
      ) : (
        <h1>{group.title}</h1>
      )}
      <div className="ticket-layout">
        <aside className="ticket-props card">
          <SnoozeControls
            kind="group"
            recordKey={group.id}
            record={group}
            disabled={pending || editing}
          />
          <div className="prop-row">
            <label htmlFor={editing ? "group-repo" : undefined}>repo</label>
            {editing ? (
              <input
                id="group-repo"
                form="group-edit"
                className="field-input"
                value={repo}
                placeholder="Repository"
                disabled={pending}
                onChange={(event) => setRepo(event.target.value)}
              />
            ) : (
              <span>{group.repo || "none"}</span>
            )}
          </div>
          <div className="prop-row">
            <label htmlFor={editing ? "group-labels" : undefined}>labels</label>
            {editing ? (
              <div>
                <input
                  id="group-labels"
                  form="group-edit"
                  className="field-input"
                  value={labels}
                  placeholder="label, another label"
                  aria-describedby="group-labels-hint"
                  disabled={pending}
                  onChange={(event) => setLabels(event.target.value)}
                />
                <span id="group-labels-hint" className="meta">
                  Separate labels with commas.
                </span>
              </div>
            ) : (
              <div className="prop-chips">
                {(group.labels ?? []).length ? (
                  (group.labels ?? []).map((label) => (
                    <span key={label} className="chip c-label">
                      {label}
                    </span>
                  ))
                ) : (
                  <span className="meta">none</span>
                )}
              </div>
            )}
          </div>
          <p className="meta" style={{ margin: 0 }}>
            created <TimeAgo iso={group.created_at} />
            <br />
            updated <TimeAgo iso={group.updated_at} />
          </p>
        </aside>
        <div className="ticket-main">
          <div className="doc-head">
            <h2 style={{ margin: 0 }}>Writeup</h2>
            {!editing && (
              <button
                className="btn-secondary btn-sm"
                disabled={pending}
                onClick={startEditing}
              >
                {group.description ? "Edit writeup" : "Add writeup"}
              </button>
            )}
          </div>
          {editing ? (
            <textarea
              aria-label="Writeup"
              form="group-edit"
              className="body-input mono"
              style={{ minHeight: 220 }}
              value={description}
              disabled={pending}
              onChange={(event) => setDescription(event.target.value)}
            />
          ) : group.description ? (
            <div className="card md" style={{ width: "100%" }}>
              <ReactMarkdown remarkPlugins={[remarkGfm]}>
                {group.description}
              </ReactMarkdown>
            </div>
          ) : (
            <p className="meta">No writeup yet.</p>
          )}
          <h2 style={{ marginTop: 20 }}>
            Tickets <span className="meta">{(group.tickets ?? []).length}</span>
          </h2>
          <div className="card">
            {sectionsLoaded &&
              ticketStatuses.map((status) => {
                const tickets = (group.tickets ?? []).filter(
                  (ticket) => ticket.status === status,
                );
                const open =
                  sections[status] ?? !["done", "cancelled"].includes(status);
                return (
                  <details
                    key={status}
                    open={open}
                    onToggle={(event) => {
                      if (event.currentTarget.open !== open)
                        toggleSection(status, event.currentTarget.open);
                    }}
                    style={{ marginBottom: 12 }}
                  >
                    <summary style={{ cursor: "pointer", padding: "8px 0" }}>
                      <span className={`badge ${status}`}>
                        {status.replaceAll("_", " ")}
                      </span>{" "}
                      <span className="meta">{tickets.length}</span>
                    </summary>
                    {tickets.map((ticket) => (
                      <TicketRow
                        key={ticket.id}
                        ticket={ticket}
                        pending={pending || editing}
                        onRemove={(key) =>
                          run(
                            () => updateGroupTicketsAction(group.id, [], [key]),
                            `${key} removed from ${group.id}`,
                          )
                        }
                      />
                    ))}
                  </details>
                );
              })}
            {(group.tickets ?? []).length === 0 && (
              <p className="meta" style={{ margin: "4px 0 8px" }}>
                No tickets in this group yet.
              </p>
            )}
            <form
              style={{ display: "flex", gap: 8 }}
              onSubmit={(event) => {
                event.preventDefault();
                const key = newTicket.trim();
                if (key)
                  run(
                    () => updateGroupTicketsAction(group.id, [key], []),
                    `${key} added to ${group.id}`,
                    () => setNewTicket(""),
                  );
              }}
            >
              <input
                className="input"
                aria-label="Ticket key"
                value={newTicket}
                placeholder="BW-n"
                disabled={pending || editing}
                onChange={(event) => setNewTicket(event.target.value)}
              />
              <button
                className="btn-secondary"
                disabled={pending || editing || !newTicket.trim()}
              >
                Add ticket
              </button>
            </form>
          </div>
          {(group.groups ?? []).length > 0 && (
            <>
              <h2 style={{ marginTop: 20 }}>Subgroups</h2>
              <div className="card">
                {(group.groups ?? []).map((child) => (
                  <Link
                    key={child.id}
                    href={`/groups/${child.id}`}
                    className="triage-item"
                  >
                    <span className="key mono">{child.id}</span>
                    <span className={`badge ${child.status}`}>
                      {child.status}
                    </span>
                    <span className="title">{child.title}</span>
                    <SnoozeBadge record={child} />
                  </Link>
                ))}
              </div>
            </>
          )}
        </div>
      </div>
    </div>
  );
}
