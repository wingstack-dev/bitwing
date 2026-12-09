"use client";

import Link from "next/link";
import { useTicketWorkspace } from "./TicketWorkspace";
import { useRouter, useSearchParams } from "next/navigation";
import { useCallback, useMemo, useState } from "react";
import { deferTicketAction } from "@/app/tasks/actions";
import { getQueue, type QueueTicket, type Ticket } from "@/lib/api";
import { FilterBar, type FacetConfig } from "./FilterBar";
import {
  inDateWindow,
  matchesSearch,
  matchesSelection,
  toggleToken,
  type FacetToken,
} from "@/lib/filters";
import { groupQueueTickets } from "@/lib/queueWorkflow";
import { toast } from "./Toasts";
import { Tooltip } from "./Tooltip";
import { useLiveRefresh } from "@/lib/useLiveRefresh";

function QueueRow({ pos, ticket }: { pos: number; ticket: QueueTicket }) {
  const workspace = useTicketWorkspace();
  return (
    <Link
      href={workspace?.ticketHref(ticket.id) ?? `/tasks/${ticket.id}`}
      data-ticket-id={ticket.id}
      className={`triage-item queue-item ${workspace?.selected === ticket.id ? "workspace-selected" : ""}`}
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
      <span className="queue-primary">
        <span className="meta mono queue-position">{pos}</span>
        {ticket.rank != null ? (
          <Tooltip content={`Ranked #${ticket.rank} in the queue`}>
            <span className="label-chip">#{ticket.rank}</span>
          </Tooltip>
        ) : (
          <span className="queue-rank-spacer" />
        )}
        <span className="key">{ticket.id}</span>
        <span className={`pri ${ticket.priority}`}>{ticket.priority}</span>
        {ticket.effort && <span className="meta">{ticket.effort}</span>}
        <span
          className={`badge ${ticket.status}`}
          title={
            ticket.workflow_key
              ? `${ticket.workflow_key}@${ticket.workflow_version}`
              : undefined
          }
        >
          {ticket.workflow_metadata?.label ?? ticket.status.replace("_", " ")}
        </span>
        <TurnChip ticket={ticket} />
        <BlockedBadge ticket={ticket} />
        <span className="title">{ticket.title}</span>
        {ticket.labels?.map((l) => (
          <span key={l} className="chip c-label">
            {l}
          </span>
        ))}
      </span>
    </Link>
  );
}

function TurnChip({ ticket }: { ticket: Ticket }) {
  const turn = ticket.turn || "none";
  return (
    <Tooltip content={TURN_HINT[turn] ?? `Waiting on ${turn}`}>
      <span className={`queue-turn turn-${turn}`}>turn {turn}</span>
    </Tooltip>
  );
}

const TURN_HINT: Record<string, string> = {
  agent: "The agent's move: groom, build, review, or land it",
  owner: "Your move: something here needs a person",
  none: "Nobody's move: blocked by a dependency, or finished",
};

function BlockedBadge({ ticket }: { ticket: Ticket }) {
  if (!ticket.blocked_by || ticket.blocked_by.length === 0) return null;
  return (
    <Tooltip content={`Blocked by ${ticket.blocked_by.join(", ")}`}>
      <span className="badge blocked">blocked</span>
    </Tooltip>
  );
}

function TriageRow({
  ticket,
  onDefer,
  onClear,
}: {
  ticket: Ticket;
  onDefer: (key: string) => void;
  onClear: (key: string) => void;
}) {
  const workspace = useTicketWorkspace();
  return (
    <div
      className={`triage-item ${workspace?.selected === ticket.id ? "workspace-selected" : ""}`}
      style={{ display: "flex", gap: 8 }}
    >
      <Link
        href={workspace?.ticketHref(ticket.id) ?? `/tasks/${ticket.id}`}
        data-ticket-id={ticket.id}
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
        style={{ display: "flex", gap: 8, alignItems: "center", flex: 1 }}
      >
        <span className="key">{ticket.id}</span>
        <span className={`pri ${ticket.priority}`}>{ticket.priority}</span>
        {ticket.effort && <span className="meta">{ticket.effort}</span>}
        <span className="title" style={{ flex: 1 }}>
          {ticket.title}
        </span>
        {ticket.labels?.map((l) => (
          <span key={l} className="chip c-label">
            {l}
          </span>
        ))}
        <BlockedBadge ticket={ticket} />
        {ticket.defer_reason && (
          <Tooltip content="Deferred with reason">
            <span className="meta" style={{ fontStyle: "italic" }}>
              {ticket.defer_reason}
            </span>
          </Tooltip>
        )}
      </Link>
      {ticket.defer_reason ? (
        <button className="facet-btn" onClick={() => onClear(ticket.id)}>
          clear
        </button>
      ) : (
        <button className="facet-btn" onClick={() => onDefer(ticket.id)}>
          defer
        </button>
      )}
    </div>
  );
}

export function QueueView({ tickets }: { tickets: QueueTicket[] }) {
  const router = useRouter();
  const searchParams = useSearchParams();
  // Facet params hold comma token lists; "-name" excludes.
  const turnTokens = searchParams.get("turn")?.split(",").filter(Boolean) ?? [];
  const labelTokens =
    searchParams.get("label")?.split(",").filter(Boolean) ?? [];
  const query = searchParams.get("q") ?? "";
  const createdWin = searchParams.get("created") ?? "";
  const updatedWin = searchParams.get("updated") ?? "";
  const [queue, setQueue] = useState<QueueTicket[]>(tickets);
  const [deferring, setDeferring] = useState<string | null>(null);
  const [reason, setReason] = useState("");

  const refresh = async () => {
    try {
      setQueue(await getQueue());
    } catch {
      // Leave the last good queue in place on a transient failure.
    }
  };

  // The store decides the order; the client only filters, groups, and numbers.
  const poll = useCallback(async () => {
    try {
      setQueue(await getQueue());
    } catch {}
  }, []);

  useLiveRefresh(poll, { leading: true });

  const facetsConfig = useMemo<FacetConfig[]>(() => {
    const countBy = (get: (t: QueueTicket) => string[]) => {
      const counts = new Map<string, number>();
      for (const t of queue)
        for (const v of get(t)) counts.set(v, (counts.get(v) ?? 0) + 1);
      return counts;
    };
    const options = (counts: Map<string, number>) =>
      [...counts.keys()]
        .sort()
        .map((v) => ({ value: v, count: counts.get(v) }));
    return [
      {
        key: "turn",
        label: "TURN",
        options: options(countBy((t) => [t.turn || "none"])),
      },
      {
        key: "label",
        label: "LABEL",
        options: options(countBy((t) => t.labels ?? [])),
      },
    ];
  }, [queue]);

  const filtered = useMemo(
    () =>
      queue.filter(
        (t) =>
          matchesSelection([t.turn || "none"], turnTokens) &&
          matchesSelection(t.labels ?? [], labelTokens) &&
          inDateWindow(t.created_at, createdWin) &&
          inDateWindow(t.updated_at, updatedWin) &&
          matchesSearch(t.title, query),
      ),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [queue, searchParams],
  );

  const setParams = (mutate: (p: URLSearchParams) => void) => {
    const p = new URLSearchParams(searchParams.toString());
    mutate(p);
    router.replace(`/queue?${p}`, { scroll: false });
  };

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

  const submitDefer = async (key: string) => {
    const text = reason.trim();
    if (!text) return;
    setDeferring(null);
    setReason("");
    const result = await deferTicketAction(key, text);
    if (result.error) toast(result.error, "error");
    else {
      toast(`${key} deferred`, "success");
      await refresh();
    }
  };

  const clearDefer = async (key: string) => {
    const result = await deferTicketAction(key, "");
    if (result.error) toast(result.error, "error");
    else {
      toast(`${key} returned to untriaged`, "success");
      await refresh();
    }
  };

  const {
    now: inFlight,
    defaultNext,
    upNext,
    deferred,
    untriaged,
    triagedCount,
  } = groupQueueTickets(filtered);
  return (
    <div className="fade-up">
      <FilterBar
        facets={facetsConfig}
        selection={{ turn: turnTokens, label: labelTokens }}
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
            for (const k of ["turn", "label", "q", "created", "updated"])
              p.delete(k);
          })
        }
      />

      {defaultNext.length > 0 && (
        <div className="meta" style={{ margin: "0 0 12px 4px" }}>
          triaged {triagedCount}/{defaultNext.length}, {untriaged.length}{" "}
          untriaged
        </div>
      )}

      <div className="card">
        <h2>Now</h2>
        {inFlight.length === 0 ? (
          <div className="empty">Nothing in flight.</div>
        ) : (
          inFlight.map((t, i) => <QueueRow key={t.id} pos={i + 1} ticket={t} />)
        )}
      </div>

      <div className="card">
        <h2>Up next</h2>
        {upNext.length === 0 ? (
          <div className="empty">
            No ranked work. Rank or defer the backlog.
          </div>
        ) : (
          upNext.map((t, i) => (
            <QueueRow key={t.id} pos={inFlight.length + i + 1} ticket={t} />
          ))
        )}
      </div>

      {deferred.length > 0 && (
        <div className="card">
          <h2>Deferred</h2>
          {deferred.map((t) => (
            <TriageRow
              key={t.id}
              ticket={t}
              onDefer={setDeferring}
              onClear={clearDefer}
            />
          ))}
        </div>
      )}

      {untriaged.length > 0 && (
        <div className="card">
          <h2>Untriaged</h2>
          {untriaged.map((t) =>
            deferring === t.id ? (
              <div
                key={t.id}
                className="triage-item"
                style={{ display: "flex", gap: 8 }}
              >
                <span className="key">{t.id}</span>
                <input
                  autoFocus
                  className="input"
                  style={{ flex: 1 }}
                  placeholder="why is this deferred?"
                  value={reason}
                  onChange={(e) => setReason(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter") submitDefer(t.id);
                    if (e.key === "Escape") {
                      setDeferring(null);
                      setReason("");
                    }
                  }}
                />
                <button className="facet-btn" onClick={() => submitDefer(t.id)}>
                  save
                </button>
                <button
                  className="facet-btn"
                  onClick={() => {
                    setDeferring(null);
                    setReason("");
                  }}
                >
                  cancel
                </button>
              </div>
            ) : (
              <TriageRow
                key={t.id}
                ticket={t}
                onDefer={(key) => {
                  setReason("");
                  setDeferring(key);
                }}
                onClear={clearDefer}
              />
            ),
          )}
        </div>
      )}
    </div>
  );
}
