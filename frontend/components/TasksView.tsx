"use client";

import Link from "next/link";
import { useTicketWorkspace } from "./TicketWorkspace";
import { useRouter, useSearchParams } from "next/navigation";
import { useEffect, useMemo, useState } from "react";
import { createPortal } from "react-dom";
import type { GroupMeta, Ticket } from "@/lib/api";
import {
  createTicketAction,
  updateTicketAction,
  type TicketFields,
} from "@/app/tasks/actions";
import { FilterableValue } from "./FilterableValue";
import { FilterBar, type FacetConfig } from "./FilterBar";
import { SnoozeBadge, SnoozeFilter, useTaskSnoozePreference } from "./Snooze";
import { snoozeFilterValue } from "@/lib/snooze";
import { toggleToken, type FacetToken, type Mode } from "@/lib/filters";
import {
  taskDayStart,
  TASK_FACETS,
  TASK_PAGE_SIZE,
  TASK_STATUS_ORDER,
  type TaskFacetKey,
  type TaskPage,
} from "@/lib/taskPage";
import { DueDate } from "./DueDate";
import { TimeAgo } from "./TimeAgo";
import { Tooltip } from "./Tooltip";
import { toast } from "./Toasts";
import { BODY_SCAFFOLD, ticketCreateBody } from "@/lib/ticketBody";

const PRIORITIES = ["P0", "P1", "P2", "P3"];
const EFFORTS = ["", "XS", "S", "M", "L", "XL"];

const CREATE_STATUSES = ["triage", "ready", "in_flight"];

function TicketForm({
  onCancel,
  onCreated,
}: {
  onCancel: () => void;
  onCreated: (id: string) => void;
}) {
  const [title, setTitle] = useState("");
  const [body, setBody] = useState(BODY_SCAFFOLD);
  const [priority, setPriority] = useState("P2");
  const [effort, setEffort] = useState("");
  const [status, setStatus] = useState("ready");
  const [repo, setRepo] = useState("");
  const [labels, setLabels] = useState("");
  const [due, setDue] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        onCancel();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [onCancel]);

  const canSubmit = title.trim() !== "" && !busy;

  const submit = async () => {
    if (!canSubmit) return;
    setBusy(true);
    const res = await createTicketAction({
      title: title.trim(),
      body: ticketCreateBody(body),
      priority,
      effort,
      status,
      repo: repo.trim(),
      labels: labels
        .split(/[\s,]+/)
        .map((l) => l.trim())
        .filter(Boolean),
      due_at: due.trim(),
    });
    setBusy(false);
    if (res.error) {
      toast(res.error, "error");
      return;
    }
    toast(`${res.id ?? "ticket"} created`, "success");
    onCreated(res.id ?? "");
  };

  return createPortal(
    <div className="editor-overlay" onClick={onCancel}>
      <div
        className="card"
        style={{ maxWidth: 680, width: "100%", margin: "auto" }}
        onClick={(e) => e.stopPropagation()}
      >
        <h2 style={{ margin: 0 }}>New ticket</h2>

        <label className="meta" style={{ marginTop: 12, display: "block" }}>
          title
        </label>
        <input
          className="field-input wide"
          placeholder="One-line ticket title"
          value={title}
          onChange={(e) => setTitle(e.target.value)}
          autoFocus
        />

        <label className="meta" style={{ marginTop: 12, display: "block" }}>
          body - a non-empty body needs Summary, What, and Why (markdown)
        </label>
        <textarea
          className="body-input"
          style={{ minHeight: 200 }}
          placeholder="Leave the scaffold untouched for a title-only ticket…"
          value={body}
          onChange={(e) => setBody(e.target.value)}
        />

        <div
          style={{
            display: "flex",
            gap: 12,
            marginTop: 12,
            flexWrap: "wrap",
          }}
        >
          <div>
            <label className="meta" style={{ display: "block" }}>
              priority
            </label>
            <select
              className="field-select"
              value={priority}
              onChange={(e) => setPriority(e.target.value)}
            >
              {PRIORITIES.map((p) => (
                <option key={p} value={p}>
                  {p}
                </option>
              ))}
            </select>
          </div>
          <div>
            <label className="meta" style={{ display: "block" }}>
              effort
            </label>
            <select
              className="field-select"
              value={effort}
              onChange={(e) => setEffort(e.target.value)}
            >
              {EFFORTS.map((s) => (
                <option key={s} value={s}>
                  {s === "" ? "–" : s}
                </option>
              ))}
            </select>
          </div>
          <div>
            <label className="meta" style={{ display: "block" }}>
              status
            </label>
            <select
              className="field-select"
              value={status}
              onChange={(e) => setStatus(e.target.value)}
            >
              {CREATE_STATUSES.map((s) => (
                <option key={s} value={s}>
                  {s.replace("_", " ")}
                </option>
              ))}
            </select>
          </div>
          <div>
            <label className="meta" style={{ display: "block" }}>
              due
            </label>
            <input
              className="field-input"
              type="date"
              value={due}
              onChange={(e) => setDue(e.target.value)}
            />
          </div>
        </div>

        <label className="meta" style={{ marginTop: 12, display: "block" }}>
          repo
        </label>
        <input
          className="field-input wide"
          placeholder="optional · bitwing"
          value={repo}
          onChange={(e) => setRepo(e.target.value)}
        />

        <label className="meta" style={{ marginTop: 12, display: "block" }}>
          labels - space or comma separated
        </label>
        <input
          className="field-input wide"
          placeholder="optional · ui fleet"
          value={labels}
          onChange={(e) => setLabels(e.target.value)}
        />

        <div
          className="btn-row"
          style={{ marginTop: 16, justifyContent: "flex-end" }}
        >
          <button className="btn-secondary" onClick={onCancel} disabled={busy}>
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

export function TasksView({
  listing,
  groupMeta = {},
}: {
  listing: TaskPage;
  groupMeta?: Record<string, GroupMeta>;
}) {
  const router = useRouter();
  const workspace = useTicketWorkspace();
  const searchParams = useSearchParams();
  useTaskSnoozePreference();
  const snooze = snoozeFilterValue(searchParams.get("snooze"));
  const [creating, setCreating] = useState(false);
  const [dayReady, setDayReady] = useState(false);

  const selected = useMemo(() => {
    const m: Record<string, string[]> = {};
    for (const f of TASK_FACETS) {
      const v = searchParams.get(f.key);
      m[f.key] = v ? v.split(",").filter(Boolean) : [];
    }
    return m;
  }, [searchParams]);
  const query = searchParams.get("q") ?? "";
  const showClosed = searchParams.get("closed") === "1";
  const groupBy = searchParams.get("groupby") === "1";
  const overdueOnly = searchParams.get("overdue") === "1";
  const escalatedOnly = searchParams.get("escalated") === "1";
  const createdWin = searchParams.get("created") ?? "";
  const updatedWin = searchParams.get("updated") ?? "";

  const todayFilter = createdWin === "today" || updatedWin === "today";
  useEffect(() => {
    if (!todayFilter) {
      setDayReady(false);
      return;
    }
    const cutoff = taskDayStart();
    if (searchParams.get("day_start") === cutoff) {
      setDayReady(true);
      return;
    }
    setDayReady(false);
    const params = new URLSearchParams(searchParams.toString());
    params.set("day_start", cutoff);
    params.delete("page");
    params.delete("snapshot");
    router.replace(`/tasks?${params}`, { scroll: false });
  }, [todayFilter, searchParams, router, listing]);

  const setParams = (mutate: (p: URLSearchParams) => void) => {
    const p = new URLSearchParams(searchParams.toString());
    mutate(p);
    if (p.get("created") === "today" || p.get("updated") === "today")
      p.set("day_start", taskDayStart());
    else p.delete("day_start");
    p.delete("page");
    p.delete("snapshot");
    router.replace(`/tasks${p.toString() ? `?${p}` : ""}`, { scroll: false });
  };

  // One URL write per batch, so tokens like "repo:bitwing -label:ui" land
  // atomically.
  const mutateTokens = (p: URLSearchParams, changes: FacetToken[]) => {
    for (const c of changes) {
      const cur = p.get(c.key)?.split(",").filter(Boolean) ?? [];
      const next = toggleToken(cur, c.value, c.mode);
      if (next.length) p.set(c.key, next.join(","));
      else p.delete(c.key);
    }
  };
  const applyTokens = (changes: FacetToken[]) =>
    setParams((p) => mutateTokens(p, changes));

  const toggleValue = (
    facet: TaskFacetKey,
    value: string,
    mode: Mode = "include",
  ) => applyTokens([{ key: facet, value, mode }]);

  const groupLabelFor = (key: string) => {
    const m = groupMeta[key];
    return m ? `${key} · ${m.title}` : key;
  };

  const facetsConfig: FacetConfig[] = listing.facets.map((facet) => ({
    ...facet,
    options: facet.options.map((option) => ({
      ...option,
      label: facet.key === "group" ? groupLabelFor(option.value) : option.value,
    })),
  }));
  const filtered = listing.tickets;

  const goToPage = (page: number) => {
    const params = new URLSearchParams(searchParams.toString());
    params.set("snapshot", String(listing.snapshot));
    if (page === 1) params.delete("page");
    else params.set("page", String(page));
    router.push(`/tasks${params.toString() ? `?${params}` : ""}`, {
      scroll: false,
    });
  };

  const clearAll = () =>
    setParams((p) => {
      for (const f of TASK_FACETS) p.delete(f.key);
      p.set("snooze", "active");
      for (const k of ["q", "created", "updated", "overdue", "escalated"])
        p.delete(k);
    });

  const saveField = async (id: string, fields: TicketFields, what: string) => {
    const result = await updateTicketAction(id, fields);
    if (result?.error) toast(result.error, "error");
    else toast(`${id} ${what} updated`, "success");
    router.refresh();
  };

  const groupChip = (key: string) => {
    const m = groupMeta[key];
    const tip = m ? `${m.title} · ${m.status}` : key;
    return (
      <Tooltip content={tip}>
        <span style={{ display: "inline-block" }}>
          <FilterableValue
            label="group"
            value={key}
            href={`/groups#${key}`}
            onFilter={(mode) => toggleValue("group", key, mode)}
          >
            <span className="label-chip mono">{key}</span>
          </FilterableValue>
        </span>
      </Tooltip>
    );
  };

  // Ungrouped tickets collect under "" and render last.
  const sections = useMemo(() => {
    const byGroup = new Map<string, Ticket[]>();
    for (const t of filtered) {
      const k = t.group ?? "";
      const arr = byGroup.get(k) ?? [];
      arr.push(t);
      byGroup.set(k, arr);
    }
    const keys = [...byGroup.keys()].sort((a, b) => {
      if (a === "") return 1;
      if (b === "") return -1;
      return a.localeCompare(b, undefined, { numeric: true });
    });
    return keys.map((k) => ({ key: k, rows: byGroup.get(k) ?? [] }));
  }, [filtered]);

  const tableHead = (
    <thead>
      <tr>
        <th>ID</th>
        <th>Pri</th>
        <th className="hide-sm">Eff</th>
        <th>Status</th>
        <th>Title</th>
        <th className="hide-md">Turn</th>
        <th className="hide-md">Group</th>
        <th className="hide-md">Repo</th>
        <th className="hide-md">Due</th>
        <th className="hide-sm">Ack</th>
        <th className="hide-sm">Updated</th>
      </tr>
    </thead>
  );

  const ticketHref = (id: string) =>
    workspace?.ticketHref(id) ?? `/tasks/${id}`;
  const selectTicket = (id: string) => {
    if (workspace)
      workspace.selectTicket(workspace.selected === id ? null : id);
    else router.push(ticketHref(id));
  };
  const compactRows = (tickets: Ticket[]) => (
    <div className="ticket-compact-list">
      {tickets.map((t) => (
        <Link
          key={t.id}
          href={ticketHref(t.id)}
          data-ticket-id={t.id}
          className={`ticket-compact-row ${workspace?.selected === t.id ? "workspace-selected" : ""}`}
          aria-current={workspace?.selected === t.id ? "true" : undefined}
          onClick={(event) => {
            if (
              event.metaKey ||
              event.ctrlKey ||
              event.shiftKey ||
              event.altKey
            )
              return;
            event.preventDefault();
            selectTicket(t.id);
          }}
        >
          <span className="ticket-compact-meta">
            <span className="key mono">{t.id}</span>
            <span className={`pri ${t.priority}`}>{t.priority}</span>
            <span className={`badge ${t.status}`}>
              {t.status.replaceAll("_", " ")}
            </span>
            <span className={`queue-turn turn-${t.turn || "none"}`}>
              {t.turn || "none"}
            </span>
          </span>
          <span className="title">{t.title}</span>
        </Link>
      ))}
    </div>
  );

  const renderRow = (t: Ticket) => (
    <tr
      key={t.id}
      data-ticket-id={t.id}
      tabIndex={0}
      className={`row-link ${workspace?.selected === t.id ? "workspace-selected" : ""}`}
      onClick={(event) => {
        if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) {
          window.open(ticketHref(t.id), "_blank", "noopener,noreferrer");
          return;
        }
        selectTicket(t.id);
      }}
    >
      <td className="meta mono">
        <Link
          href={ticketHref(t.id)}
          onClick={(event) => {
            event.stopPropagation();
            if (
              event.metaKey ||
              event.ctrlKey ||
              event.shiftKey ||
              event.altKey
            )
              return;
            event.preventDefault();
            selectTicket(t.id);
          }}
        >
          {t.id}
        </Link>
      </td>
      <td onClick={(e) => e.stopPropagation()}>
        <Tooltip content="Set priority">
          <select
            className={`field-select pri ${t.priority}`}
            value={t.priority}
            onChange={(e) =>
              saveField(t.id, { priority: e.target.value }, "priority")
            }
          >
            {PRIORITIES.map((p) => (
              <option key={p} value={p}>
                {p}
              </option>
            ))}
          </select>
        </Tooltip>
      </td>
      <td className="hide-sm" onClick={(e) => e.stopPropagation()}>
        <Tooltip content="Set effort">
          <select
            className="field-select"
            value={t.effort ?? ""}
            onChange={(e) =>
              saveField(t.id, { effort: e.target.value }, "effort")
            }
          >
            {EFFORTS.map((s) => (
              <option key={s} value={s}>
                {s === "" ? "–" : s}
              </option>
            ))}
          </select>
        </Tooltip>
      </td>
      <td onClick={(e) => e.stopPropagation()}>
        <Tooltip content="Set status">
          <select
            className={`field-select badge ${t.status}`}
            value={t.status}
            onChange={(e) =>
              saveField(t.id, { status: e.target.value }, "status")
            }
          >
            {TASK_STATUS_ORDER.map((s) => (
              <option key={s} value={s}>
                {s.replace("_", " ")}
              </option>
            ))}
          </select>
        </Tooltip>
      </td>
      <td>
        {t.title} <SnoozeBadge record={t} />
        {(t.labels ?? []).map((l) => (
          <span key={l} onClick={(e) => e.stopPropagation()}>
            <FilterableValue
              label="label"
              value={l}
              onFilter={(mode) => toggleValue("label", l, mode)}
            >
              <span className="label-chip">{l}</span>
            </FilterableValue>
          </span>
        ))}
      </td>
      <td className="meta hide-md" onClick={(e) => e.stopPropagation()}>
        <FilterableValue
          label="turn"
          value={t.turn || "none"}
          onFilter={(mode) => toggleValue("turn", t.turn || "none", mode)}
        >
          <span className={`queue-turn turn-${t.turn || "none"}`}>
            {t.turn || "none"}
          </span>
        </FilterableValue>
      </td>
      <td className="meta hide-md" onClick={(e) => e.stopPropagation()}>
        {t.group && groupChip(t.group)}
      </td>
      <td className="meta hide-md" onClick={(e) => e.stopPropagation()}>
        {t.repo && (
          <FilterableValue
            label="repo"
            value={t.repo}
            onFilter={(mode) => toggleValue("repo", t.repo!, mode)}
          >
            {t.repo}
          </FilterableValue>
        )}
      </td>
      <td className="meta hide-md" onClick={(e) => e.stopPropagation()}>
        <DueDate iso={t.due_at} />
      </td>
      <td className="hide-sm" onClick={(e) => e.stopPropagation()}>
        <Tooltip
          content={
            t.acknowledged_at
              ? "You acknowledged this result"
              : "Mark that you inspected this result"
          }
        >
          <input
            type="checkbox"
            checked={!!t.acknowledged_at}
            onChange={(e) =>
              saveField(
                t.id,
                { acknowledged: e.target.checked },
                "acknowledgement",
              )
            }
          />
        </Tooltip>
      </td>
      <td className="hide-sm" onClick={(e) => e.stopPropagation()}>
        <TimeAgo iso={t.updated_at} />
      </td>
    </tr>
  );

  if (todayFilter && !dayReady) {
    return (
      <div className="card meta" role="status" aria-busy="true">
        Loading tasks…
      </div>
    );
  }

  return (
    <div className="fade-up">
      <FilterBar
        facets={facetsConfig}
        selection={selected}
        onToggle={applyTokens}
        search={query}
        onSearchChange={(q, tokens) =>
          setParams((p) => {
            mutateTokens(p, tokens);
            if (q) p.set("q", q);
            else p.delete("q");
          })
        }
        searchPlaceholder="Search: space between filters. Use prefix - to negate."
        dates={{ created: createdWin, updated: updatedWin }}
        onDateChange={(field, win) =>
          setParams((p) => {
            if (win) p.set(field, win);
            else p.delete(field);
          })
        }
        onClearAll={clearAll}
        trailing={
          <Tooltip content="Create a ticket without leaving the UI">
            <button onClick={() => setCreating(true)}>New ticket</button>
          </Tooltip>
        }
      >
        <SnoozeFilter
          value={snooze}
          onChange={(value) => setParams((p) => p.set("snooze", value))}
        />
        <Tooltip content="Include done and cancelled tasks">
          <label className="toggle-closed">
            <input
              type="checkbox"
              checked={showClosed}
              onChange={(e) =>
                setParams((p) => {
                  if (e.target.checked) p.set("closed", "1");
                  else p.delete("closed");
                })
              }
            />
            show closed
          </label>
        </Tooltip>
        <Tooltip content="Cluster tasks into collapsible sections by group">
          <label className="toggle-closed">
            <input
              type="checkbox"
              checked={groupBy}
              onChange={(e) =>
                setParams((p) => {
                  if (e.target.checked) p.set("groupby", "1");
                  else p.delete("groupby");
                })
              }
            />
            group by group
          </label>
        </Tooltip>
        <Tooltip content="Only tickets past their due date, matching ticket list --overdue">
          <label className="toggle-closed">
            <input
              type="checkbox"
              checked={overdueOnly}
              onChange={(e) =>
                setParams((p) => {
                  if (e.target.checked) p.set("overdue", "1");
                  else p.delete("overdue");
                })
              }
            />
            overdue
          </label>
        </Tooltip>
        <Tooltip content="Only tickets with an open escalation, matching ticket list --escalated">
          <label className="toggle-closed">
            <input
              type="checkbox"
              checked={escalatedOnly}
              onChange={(e) =>
                setParams((p) => {
                  if (e.target.checked) p.set("escalated", "1");
                  else p.delete("escalated");
                })
              }
            />
            escalated
          </label>
        </Tooltip>
      </FilterBar>

      {creating && (
        <TicketForm
          onCancel={() => setCreating(false)}
          onCreated={(id) => {
            setCreating(false);
            if (id) {
              if (workspace) workspace.selectTicket(id);
              else router.push(`/tasks/${id}`);
            } else router.refresh();
          }}
        />
      )}

      {groupBy ? (
        <div className="fade-up">
          {sections.map(({ key, rows }) => {
            const m = key ? groupMeta[key] : undefined;
            const title = key ? (m ? `${key} · ${m.title}` : key) : "Ungrouped";
            return (
              <details
                key={key || "ungrouped"}
                className="card group-section"
                open
              >
                <summary className="group-section-head">
                  <span className="key mono">{title}</span>
                  {m && <span className={`badge ${m.status}`}>{m.status}</span>}
                  {key && (
                    <a
                      href={`/groups#${key}`}
                      className="meta"
                      onClick={(e) => e.stopPropagation()}
                    >
                      open group ↗
                    </a>
                  )}
                  <span style={{ flex: 1 }} />
                  <span className="meta">
                    {rows.length} of {listing.groupCounts[key]}
                  </span>
                </summary>
                {workspace?.selected ? (
                  compactRows(rows)
                ) : (
                  <div className="table-wrap">
                    <table className="table">
                      {tableHead}
                      <tbody>{rows.map(renderRow)}</tbody>
                    </table>
                  </div>
                )}
              </details>
            );
          })}
        </div>
      ) : (
        <div className="card" style={{ padding: 0 }}>
          {workspace?.selected ? (
            compactRows(filtered)
          ) : (
            <div className="table-wrap">
              <table className="table">
                {tableHead}
                <tbody>{filtered.map(renderRow)}</tbody>
              </table>
            </div>
          )}
        </div>
      )}
      {filtered.length === 0 && (
        <div className="empty">No tasks match the current filters.</div>
      )}
      <nav aria-label="Task pages" className="task-pagination">
        <span className="meta" aria-live="polite">
          {listing.matched === 0 ? 0 : (listing.page - 1) * TASK_PAGE_SIZE + 1}–
          {Math.min(listing.page * TASK_PAGE_SIZE, listing.matched)} of{" "}
          {listing.matched} matching tasks ({listing.total} total)
        </span>
        <Tooltip content="Show the previous page of matching tasks">
          <button
            disabled={listing.page === 1}
            onClick={() => goToPage(listing.page - 1)}
          >
            Previous page
          </button>
        </Tooltip>
        <span className="meta">
          Page {listing.page} of {listing.pages}
        </span>
        <Tooltip content="Show the next page of matching tasks">
          <button
            disabled={listing.page === listing.pages}
            onClick={() => goToPage(listing.page + 1)}
          >
            Next page
          </button>
        </Tooltip>
      </nav>
    </div>
  );
}
