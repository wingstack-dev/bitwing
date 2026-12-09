"use client";

import Link from "next/link";
import { useTicketWorkspace } from "./TicketWorkspace";
import { useRouter, useSearchParams } from "next/navigation";
import { useEffect, useMemo, useRef, useState, useTransition } from "react";
import {
  GROUP_SECTIONS,
  type GroupListNode,
  type GroupListTicket,
  flattenGroups,
  groupFilterQuery,
  groupProgress,
  groupStatusValues,
  groupTreeMatches,
  sortGroupTree,
} from "@/lib/groupList";
import { updateGroupAction } from "@/app/groups/actions";
import { toast } from "./Toasts";
import { FilterableValue } from "./FilterableValue";
import { FilterBar, type FacetConfig } from "./FilterBar";
import {
  compareGroups,
  formatSortSpec,
  inDateWindow,
  matchesSearch,
  matchesSelection,
  parseSortSpec,
  toggleToken,
  type FacetToken,
  type SortSpec,
} from "@/lib/filters";
import { NewGroupForm } from "./NewGroupForm";
import { Tooltip } from "./Tooltip";
import { TimeAgo } from "./TimeAgo";
import { SnoozeBadge, SnoozeFilter } from "./Snooze";
import { snoozeFilterValue } from "@/lib/snooze";

const EXPANDED_KEY = "bw.groups.expanded";
const SECTIONS_KEY = "bw.groups.sections";
const FILTER_KEY = "bw.groups.filters";
const SORT_KEYS = ["updated", "created", "title"];
const DEFAULT_SORT: SortSpec = { key: "updated", dir: "desc" };

function readExpanded(key: string): Record<string, boolean> {
  try {
    const value = JSON.parse(localStorage.getItem(key) ?? "{}");
    if (!value || typeof value !== "object" || Array.isArray(value)) return {};
    return Object.fromEntries(
      Object.entries(value).filter(([, v]) => typeof v === "boolean"),
    ) as Record<string, boolean>;
  } catch {
    return {};
  }
}

function persist(key: string, value: string) {
  try {
    localStorage.setItem(key, value);
  } catch {
    /* Preferences still apply for this visit. */
  }
}

function TicketRow({ ticket }: { ticket: GroupListTicket }) {
  const workspace = useTicketWorkspace();
  return (
    <Link
      href={workspace?.ticketHref(ticket.id) ?? `/tasks/${ticket.id}`}
      data-ticket-id={ticket.id}
      className={`triage-item ${workspace?.selected === ticket.id ? "workspace-selected" : ""}`}
      aria-current={workspace?.selected === ticket.id ? "true" : undefined}
      onClick={(event) => {
        if (
          !workspace ||
          event.metaKey ||
          event.ctrlKey ||
          event.shiftKey ||
          event.altKey
        )
          return;
        event.preventDefault();
        workspace.selectTicket(
          workspace.selected === ticket.id ? null : ticket.id,
        );
      }}
    >
      <span className="key">{ticket.id}</span>
      <span className={`pri ${ticket.priority}`}>{ticket.priority}</span>
      <span className={`badge ${ticket.status}`}>
        {ticket.status.replace("_", " ")}
      </span>
      <span className="title">{ticket.title}</span>
      <SnoozeBadge record={ticket} />
      <span
        className="ticket-activity"
        data-activity-at={ticket.last_activity_at ?? ticket.updated_at}
      >
        <TimeAgo iso={ticket.last_activity_at ?? ticket.updated_at} />
      </span>
    </Link>
  );
}

function GroupCard({
  node,
  expandedMap,
  onToggleExpand,
  onFilter,
}: {
  node: GroupListNode;
  expandedMap: Record<string, boolean>;
  onToggleExpand: (id: string, open: boolean) => void;
  onFilter: (changes: FacetToken[]) => void;
}) {
  const router = useRouter();
  const [pending, startTransition] = useTransition();
  const { done, total } = groupProgress(node);
  const pct = total === 0 ? 0 : Math.round((done / total) * 100);
  const expanded = expandedMap[node.id] ?? false;

  return (
    <div
      className={`card group-card ${expanded ? "" : "collapsed"}`}
      id={node.id}
    >
      <div className="group-head">
        <button
          className={`group-toggle ${expanded ? "open" : ""}`}
          aria-expanded={expanded}
          aria-label={`${expanded ? "Collapse" : "Expand"} ${node.title}`}
          title={expanded ? "Collapse group" : "Expand group"}
          onClick={() => onToggleExpand(node.id, !expanded)}
        >
          ▸
        </button>
        <Link href={`/groups/${node.id}`} className="group-title-link">
          <span className="key mono">{node.id}</span>
          <h2 style={{ margin: 0 }}>{node.title}</h2>
        </Link>
        <SnoozeBadge record={node} />
        {node.parent && (
          <Link className="meta mono" href={`/groups/${node.parent}`}>
            in {node.parent}
          </Link>
        )}
        {node.repo && (
          <FilterableValue
            label="repository"
            value={node.repo}
            onFilter={(mode) =>
              onFilter([{ key: "repo", value: node.repo!, mode }])
            }
          >
            <span className="chip c-repo">{node.repo}</span>
          </FilterableValue>
        )}
        {expanded &&
          (node.labels ?? []).map((label) => (
            <FilterableValue
              key={label}
              label="label"
              value={label}
              onFilter={(mode) =>
                onFilter([{ key: "label", value: label, mode }])
              }
            >
              <span className="chip c-label">{label}</span>
            </FilterableValue>
          ))}
        <span style={{ flex: 1 }} />
        <Tooltip
          content={`${done} of ${total} tickets completed or cancelled. Group status is set manually.`}
        >
          <span className="group-progress">
            <span className="bar">
              <span className="fill" style={{ width: `${pct}%` }} />
            </span>
            <span className="meta">
              {done}/{total}
            </span>
          </span>
        </Tooltip>
        {node.complete && (
          <span
            className="chip c-label"
            title="All descendant tickets are terminal; the group status is still your choice"
          >
            Completed
          </span>
        )}
        <TimeAgo iso={node.updated_at} />
        <Link className="facet-btn" href={`/groups/${node.id}`}>
          Edit
        </Link>
        <select
          className="field-select"
          aria-label={`Status of ${node.id}`}
          title="Group status is chosen manually, independently of ticket progress"
          value={node.status}
          disabled={pending}
          onChange={(event) => {
            const status = event.target
              .value as (typeof GROUP_SECTIONS)[number];
            startTransition(async () => {
              const result = await updateGroupAction(node.id, { status });
              if (result.error) toast(result.error, "error");
              else {
                toast(`Group moved to ${status.replace("_", " ")}`, "success");
                router.refresh();
              }
            });
          }}
        >
          {GROUP_SECTIONS.map((status) => (
            <option key={status} value={status}>
              {status.replace("_", " ")}
            </option>
          ))}
        </select>
      </div>
      {expanded && (
        <>
          {node.description && <p className="meta">{node.description}</p>}

          {(node.tickets ?? []).map((t) => (
            <TicketRow key={t.id} ticket={t} />
          ))}
          {(node.tickets ?? []).length === 0 &&
            (node.groups ?? []).length === 0 && (
              <p className="meta" style={{ margin: "4px 0 0" }}>
                Empty group. Add tickets with{" "}
                <code>bitwing group add -g {node.id} -t BW-n</code>.
              </p>
            )}

          {(node.groups ?? []).length > 0 && (
            <div className="group-children">
              {(node.groups ?? []).map((child) => (
                <GroupCard
                  key={child.id}
                  node={child}
                  expandedMap={expandedMap}
                  onToggleExpand={onToggleExpand}
                  onFilter={onFilter}
                />
              ))}
            </div>
          )}
        </>
      )}
    </div>
  );
}

function readStatusTokens(raw: string | null): string[] {
  if (raw === null || raw === "") return [];
  if (raw === "all") return [];
  return raw.split(",").filter(Boolean);
}

export function GroupsView({ groups }: { groups: GroupListNode[] }) {
  const router = useRouter();
  const searchParams = useSearchParams();
  const [creating, setCreating] = useState(false);
  const snooze = snoozeFilterValue(searchParams.get("snooze"));
  // Roots only: a subgroup lives inside its parent's card, never as a card of
  // its own, and a snooze filter keeps a tree whose subgroup is snoozed.
  const rows = useMemo(
    () =>
      groups.filter(
        (group) =>
          snooze !== "snoozed" ||
          groupTreeMatches(group, (g) => Boolean(g.effective_snoozed_until)),
      ),
    [groups, snooze],
  );
  const paramsRef = useRef(searchParams.toString());
  const restoring = useRef<string | null>(null);
  const restored = useRef(false);
  useEffect(() => {
    paramsRef.current = searchParams.toString();
    if (!restored.current) {
      restored.current = true;
      if (!groupFilterQuery(searchParams.toString())) {
        try {
          const saved = groupFilterQuery(
            localStorage.getItem(FILTER_KEY) ?? "",
          );
          if (saved) {
            restoring.current = saved;
            const params = new URLSearchParams(searchParams.toString());
            new URLSearchParams(saved).forEach((value, key) =>
              params.set(key, value),
            );
            paramsRef.current = params.toString();
            router.replace(`/groups?${params}`, { scroll: false });
            return;
          }
        } catch {
          /* Use the URL when storage is unavailable. */
        }
      }
    }
    if (
      restoring.current &&
      groupFilterQuery(searchParams.toString()) !== restoring.current
    )
      return;
    restoring.current = null;
    persist(FILTER_KEY, groupFilterQuery(searchParams.toString()));
  }, [searchParams, router]);

  const statusTokens = readStatusTokens(searchParams.get("show"));
  const completionTokens =
    searchParams.get("completion")?.split(",").filter(Boolean) ?? [];
  const repoTokens = searchParams.get("repo")?.split(",").filter(Boolean) ?? [];
  const labelTokens =
    searchParams.get("label")?.split(",").filter(Boolean) ?? [];
  const query = searchParams.get("q") ?? "";
  const createdWin = searchParams.get("created") ?? "";
  const updatedWin = searchParams.get("updated") ?? "";
  const sort = parseSortSpec(searchParams.get("sort"), SORT_KEYS, DEFAULT_SORT);

  const [expandedMap, setExpandedMap] = useState<Record<string, boolean>>({});
  const [sections, setSections] = useState<Record<string, boolean>>({});
  useEffect(() => {
    setExpandedMap(readExpanded(EXPANDED_KEY));
    setSections(readExpanded(SECTIONS_KEY));
  }, []);
  const persistExpanded = (next: Record<string, boolean>) => {
    setExpandedMap(next);
    persist(EXPANDED_KEY, JSON.stringify(next));
  };
  const toggleSection = (status: string, open: boolean) => {
    const next = { ...sections, [status]: open };
    setSections(next);
    persist(SECTIONS_KEY, JSON.stringify(next));
  };
  const toggleExpand = (id: string, open: boolean) =>
    persistExpanded({ ...expandedMap, [id]: open });
  const allIds = useMemo(
    () => flattenGroups(rows).map((group) => group.id),
    [rows],
  );
  const setAllExpanded = (open: boolean) => {
    const next = { ...expandedMap };
    for (const id of allIds) next[id] = open;
    persistExpanded(next);
    const nextSections = Object.fromEntries(
      GROUP_SECTIONS.map((status) => [status, open]),
    );
    setSections(nextSections);
    persist(SECTIONS_KEY, JSON.stringify(nextSections));
  };

  const setParams = (mutate: (p: URLSearchParams) => void) => {
    const p = new URLSearchParams(paramsRef.current);
    mutate(p);
    paramsRef.current = p.toString();
    restoring.current = null;
    persist(FILTER_KEY, groupFilterQuery(p.toString()));
    router.replace(`/groups?${p}`, { scroll: false });
  };

  // Status selections retain the existing show URL key.
  const mutateTokens = (p: URLSearchParams, changes: FacetToken[]) => {
    for (const c of changes) {
      if (c.key === "status") {
        const next = toggleToken(
          readStatusTokens(p.get("show")),
          c.value,
          c.mode,
        );
        if (next.length === 0) p.set("show", "all");
        else p.set("show", next.join(","));
      } else {
        const cur = p.get(c.key)?.split(",").filter(Boolean) ?? [];
        const next = toggleToken(cur, c.value, c.mode);
        if (next.length) p.set(c.key, next.join(","));
        else p.delete(c.key);
      }
    }
  };
  const applyTokens = (changes: FacetToken[]) =>
    setParams((p) => mutateTokens(p, changes));

  const facetsConfig = useMemo<FacetConfig[]>(() => {
    const countBy = (get: (g: GroupListNode) => string[]) => {
      const counts = new Map<string, number>();
      for (const g of flattenGroups(rows))
        for (const v of get(g)) counts.set(v, (counts.get(v) ?? 0) + 1);
      return counts;
    };
    const statusCounts = countBy(groupStatusValues);
    const completionCounts = countBy((g) => [
      g.complete ? "completed" : "incomplete",
    ]);
    const repoCounts = countBy((g) => (g.repo ? [g.repo] : []));
    const labelCounts = countBy((g) => g.labels ?? []);
    const options = (counts: Map<string, number>, order?: string[]) => {
      const values = order
        ? order.filter((v) => counts.has(v))
        : [...counts.keys()].sort();
      return values.map((v) => ({
        value: v,
        label: v.replace("_", " "),
        count: counts.get(v),
      }));
    };
    return [
      {
        key: "status",
        label: "STATUS",
        options: options(statusCounts, [...GROUP_SECTIONS]),
      },
      {
        key: "completion",
        label: "PROGRESS",
        options: options(completionCounts, ["completed", "incomplete"]),
      },
      { key: "repo", label: "REPO", options: options(repoCounts) },
      { key: "label", label: "LABEL", options: options(labelCounts) },
    ];
  }, [rows]);

  const filtered = useMemo(() => {
    const matches = (g: GroupListNode) =>
      matchesSelection(groupStatusValues(g), statusTokens) &&
      matchesSelection(
        [g.complete ? "completed" : "incomplete"],
        completionTokens,
      ) &&
      matchesSelection(g.repo ? [g.repo] : [], repoTokens) &&
      matchesSelection(g.labels ?? [], labelTokens) &&
      inDateWindow(g.created_at, createdWin) &&
      inDateWindow(g.updated_at, updatedWin) &&
      matchesSearch(
        [g.id, g.title, g.description ?? "", g.parent ?? ""].join(" "),
        query,
      );
    const selected = rows.filter((g) => groupTreeMatches(g, matches));
    return sortGroupTree(selected, (a, b) => compareGroups(a, b, sort));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [rows, searchParams]);

  const setSort = (next: SortSpec) =>
    setParams((p) => {
      if (next.key === DEFAULT_SORT.key && next.dir === DEFAULT_SORT.dir)
        p.delete("sort");
      else p.set("sort", formatSortSpec(next));
    });

  const goToCreated = (key: string) => {
    setCreating(false);
    if (key) router.push(`/groups/${key}`);
    else router.refresh();
  };

  if (groups.length === 0) {
    return (
      <div className="panel fade-up">
        <div className="empty">
          No groups yet. Create one here, or with{" "}
          <code>bitwing group create -t &quot;feature x&quot;</code>, and add
          tickets to it.
        </div>
        <div className="btn-row" style={{ justifyContent: "center" }}>
          <Tooltip content="Create a group without leaving the UI">
            <button onClick={() => setCreating(true)}>New group</button>
          </Tooltip>
        </div>
        {creating && (
          <NewGroupForm
            onCancel={() => setCreating(false)}
            onCreated={goToCreated}
          />
        )}
      </div>
    );
  }

  return (
    <div className="fade-up">
      {creating && (
        <NewGroupForm
          onCancel={() => setCreating(false)}
          onCreated={goToCreated}
        />
      )}
      <FilterBar
        facets={facetsConfig}
        selection={{
          status: statusTokens,
          completion: completionTokens,
          repo: repoTokens,
          label: labelTokens,
        }}
        onToggle={applyTokens}
        search={query}
        onSearchChange={(q, tokens) =>
          setParams((p) => {
            mutateTokens(p, tokens);
            if (q) p.set("q", q);
            else p.delete("q");
          })
        }
        dates={{ created: createdWin, updated: updatedWin }}
        onDateChange={(field, win) =>
          setParams((p) => {
            if (win) p.set(field, win);
            else p.delete(field);
          })
        }
        onClearAll={() =>
          setParams((p) => {
            for (const k of [
              "show",
              "completion",
              "repo",
              "label",
              "q",
              "created",
              "updated",
              "sort",
              "snooze",
            ])
              p.delete(k);
            p.set("show", "all");
            p.set("snooze", "active");
          })
        }
        trailing={
          <span style={{ display: "inline-flex", gap: 8 }}>
            <button className="facet-btn" onClick={() => setAllExpanded(true)}>
              Expand all
            </button>
            <button className="facet-btn" onClick={() => setAllExpanded(false)}>
              Collapse all
            </button>
            <Tooltip content="Create a group without leaving the UI">
              <button onClick={() => setCreating(true)}>New group</button>
            </Tooltip>
          </span>
        }
      >
        <SnoozeFilter
          value={snooze}
          onChange={(value) => setParams((p) => p.set("snooze", value))}
        />
        <label className="toggle-closed">
          sort
          <select
            className="field-select"
            value={sort.key}
            onChange={(e) =>
              setSort({
                key: e.target.value,
                dir: e.target.value === "title" ? "asc" : "desc",
              })
            }
          >
            {SORT_KEYS.map((k) => (
              <option key={k} value={k}>
                {k}
              </option>
            ))}
          </select>
        </label>
        <Tooltip content="Flip sort direction">
          <button
            className="facet-btn"
            onClick={() =>
              setSort({ ...sort, dir: sort.dir === "desc" ? "asc" : "desc" })
            }
          >
            {sort.dir === "desc" ? "↓" : "↑"}
          </button>
        </Tooltip>
      </FilterBar>

      <p className="meta">
        {filtered.length} of {rows.length} groups · Filters and sections are
        remembered on this browser.
      </p>
      {filtered.length === 0 ? (
        <div className="panel">
          <div className="empty">No groups match this filter.</div>
        </div>
      ) : (
        <div className="group-sections">
          {GROUP_SECTIONS.map((status) => {
            const members = filtered.filter((group) => group.status === status);
            if (!members.length) return null;
            const expanded =
              sections[status] ??
              (!["done", "cancelled"].includes(status) ||
                statusTokens.includes(status));
            return (
              <section key={status} className="group-status-section">
                <button
                  className="group-section-heading"
                  aria-expanded={expanded}
                  aria-controls={`groups-${status}`}
                  onClick={() => toggleSection(status, !expanded)}
                >
                  <span aria-hidden="true">{expanded ? "▾" : "▸"}</span>
                  <span className={`badge ${status}`}>
                    {status.replace("_", " ")}
                  </span>
                  <span className="meta">{members.length}</span>
                </button>
                {expanded && (
                  <div id={`groups-${status}`} className="card-list stagger">
                    {members.map((g) => (
                      <GroupCard
                        key={g.id}
                        node={g}
                        expandedMap={expandedMap}
                        onToggleExpand={toggleExpand}
                        onFilter={applyTokens}
                      />
                    ))}
                  </div>
                )}
              </section>
            );
          })}
        </div>
      )}
    </div>
  );
}
