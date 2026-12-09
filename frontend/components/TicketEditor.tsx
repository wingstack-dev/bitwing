"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { SnoozeControls } from "./Snooze";
import { useEffect, useRef, useState, useTransition } from "react";
import type {
  AwaitingHuman,
  LinkRef,
  Revision,
  Ticket,
  TicketDeliveryContract,
  TicketLinks,
  TicketReport,
  TimelineEntry,
} from "@/lib/api";
import { extLinks, getTicketRevisions, orderedReportSections } from "@/lib/api";
import {
  ackTicketAction,
  addCommentAction,
  closeAsDuplicateAction,
  handOffEscalationAction,
  linkTicketAction,
  optOutDeliveryContractAction,
  pinDeliveryContractsAction,
  resolveEscalationAction,
  unlinkTicketAction,
  updateLabelsAction,
  updateTicketAction,
  type TicketFields,
} from "@/app/tasks/actions";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { overdueDay } from "@/lib/format";
import { Tooltip } from "./Tooltip";
import { TimeAgo } from "./TimeAgo";
import { toast } from "./Toasts";
import { HistoryMenu } from "./HistoryMenu";
import { Timeline } from "./Timeline";

const STATUSES = ["triage", "ready", "in_flight", "done", "cancelled"];
const PRIORITIES = ["P0", "P1", "P2", "P3"];
const EFFORTS = ["", "XS", "S", "M", "L", "XL"];

// Suggestions only: the server accepts any audience name and refuses only the
// one already holding the question.
const HANDOFF_AUDIENCES = ["agent", "owner"];

function elapsed(ms: number): string {
  if (ms < 1000) return `${ms}ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`;
  return `${(ms / 60_000).toFixed(1)}m`;
}

function DeliveryContractView({
  contract,
  ticketId,
  pending,
  run,
}: {
  contract: TicketDeliveryContract;
  ticketId: string;
  pending: boolean;
  run: (fn: () => Promise<{ error?: string }>, success?: string) => void;
}) {
  // Armed per repository: the first click opens the required reason input, the
  // second records the decision, so a stray click never drops a contract.
  const [armedOptOut, setArmedOptOut] = useState<string | null>(null);
  const [optOutReason, setOptOutReason] = useState("");
  const [pinRepo, setPinRepo] = useState("");

  const optOutControls = (repository: string) =>
    armedOptOut === repository ? (
      <>
        <input
          className="field-input"
          value={optOutReason}
          placeholder="why this contract does not apply"
          autoFocus
          onChange={(e) => setOptOutReason(e.target.value)}
        />
        <button
          className="btn-danger btn-sm"
          disabled={pending || !optOutReason.trim()}
          onClick={() => {
            const reason = optOutReason.trim();
            run(
              () => optOutDeliveryContractAction(ticketId, repository, reason),
              `opted ${repository} out`,
            );
            setArmedOptOut(null);
            setOptOutReason("");
          }}
        >
          Really opt out?
        </button>
        <button
          className="btn-secondary btn-sm"
          disabled={pending}
          onClick={() => {
            setArmedOptOut(null);
            setOptOutReason("");
          }}
        >
          Cancel
        </button>
      </>
    ) : (
      <Tooltip content="Record a durable reason not to apply this repository's delivery profile">
        <button
          className="btn-secondary btn-sm"
          disabled={pending}
          onClick={() => {
            setArmedOptOut(repository);
            setOptOutReason("");
          }}
        >
          Opt out
        </button>
      </Tooltip>
    );

  return (
    <>
      <h2 style={{ marginTop: 20 }}>Delivery contract</h2>
      <div className="card">
        <div className="field-row" style={{ gap: 8, marginBottom: 14 }}>
          <Tooltip content="Repository to pin; blank pins every matching repository">
            <input
              className="field-input"
              value={pinRepo}
              placeholder="repository (blank = all)"
              onChange={(e) => setPinRepo(e.target.value)}
            />
          </Tooltip>
          <Tooltip content="Re-resolve and pin the matching delivery profiles, clearing any standing opt-out">
            <button
              className="btn-secondary btn-sm"
              disabled={pending}
              onClick={() => {
                const repository = pinRepo.trim();
                run(
                  () =>
                    pinDeliveryContractsAction(
                      ticketId,
                      repository || undefined,
                    ),
                  repository ? `pinned ${repository}` : "contracts pinned",
                );
                setPinRepo("");
              }}
            >
              Pin contracts
            </button>
          </Tooltip>
        </div>
        {(contract.opt_outs ?? []).map((decision) => (
          <div
            key={`opt-out/${decision.repository}`}
            style={{ marginBottom: 14 }}
          >
            <div className="field-row" style={{ gap: 8 }}>
              <strong>{decision.repository}</strong>
              <span className="badge cancelled">profile not applied</span>
            </div>
            <p className="meta" style={{ margin: "6px 0 0" }}>
              {decision.reason}
              {decision.actor ? ` · ${decision.actor}` : ""}
            </p>
          </div>
        ))}
        {contract.pins.map((pin) => {
          const optedOut = (contract.opt_outs ?? []).some(
            (decision) => decision.repository === pin.repository,
          );
          return (
            <div key={pin.repository} style={{ marginBottom: 14 }}>
              <div
                className="field-row"
                style={{ gap: 8, alignItems: "center", flexWrap: "wrap" }}
              >
                <strong>{pin.repository}</strong>
                <span className="chip mono">
                  {pin.profile_key}@{pin.profile_version}
                </span>
                {optedOut && <span className="meta">superseded snapshot</span>}
                {!optedOut && optOutControls(pin.repository)}
              </div>
              {(contract.obligations ?? [])
                .filter((ob) => ob.repository === pin.repository)
                .map((ob) => (
                  <div
                    key={`${ob.repository}/${ob.stage.key}`}
                    className="field-row"
                    style={{ gap: 8, marginTop: 7, alignItems: "center" }}
                  >
                    <span
                      className={`badge ${ob.satisfied ? "done" : ob.stage.required ? "open" : "cancelled"}`}
                    >
                      {ob.disposition ??
                        (ob.stage.required ? "open" : "optional")}
                    </span>
                    <span>{ob.stage.title || ob.stage.key}</span>
                    {ob.stage.actor_profile && (
                      <span className="meta">· {ob.stage.actor_profile}</span>
                    )}
                    {(ob.stage.policy_refs ?? []).map((policy) => (
                      <Tooltip key={policy.ref} content={policy.ref}>
                        <span className="chip mono">
                          {policy.visibility === "private"
                            ? "private"
                            : "policy"}
                        </span>
                      </Tooltip>
                    ))}
                  </div>
                ))}
            </div>
          );
        })}
        {contract.runs.length > 0 && (
          <>
            <p className="meta" style={{ marginBottom: 6 }}>
              Stage attempts
            </p>
            {contract.runs.map((run) => (
              <div
                key={run.id}
                className="field-row"
                style={{ gap: 8, marginTop: 5 }}
              >
                <span
                  className={`badge ${run.outcome === "success" ? "done" : run.outcome === "failed" ? "open" : run.outcome ? "cancelled" : "in_flight"}`}
                >
                  {run.outcome || "running"}
                </span>
                <span className="mono">
                  {run.repository}/{run.stage} #{run.attempt}
                </span>
                <span className="meta">
                  {run.holder} · {elapsed(run.duration_ms)}
                </span>
              </div>
            ))}
          </>
        )}
        {(contract.actor_durations ?? []).length > 0 && (
          <p className="meta" style={{ marginBottom: 0, marginTop: 12 }}>
            Actors:{" "}
            {contract.actor_durations
              .map((d) => `${d.key} ${elapsed(d.duration_ms)}`)
              .join(" · ")}
          </p>
        )}
      </div>
    </>
  );
}

function ClosingReportView({ report }: { report: TicketReport }) {
  const sections = orderedReportSections(report.sections);
  if (sections.length === 0) return null;
  const stamp = report.updated_at ?? report.created_at;
  return (
    <>
      <div
        className="field-row"
        style={{ marginTop: 20, gap: 10, alignItems: "baseline" }}
      >
        <h2 style={{ margin: 0 }}>Closing report</h2>
        {stamp && (
          <span className="meta" style={{ fontSize: 12 }}>
            recorded <TimeAgo iso={stamp} />
          </span>
        )}
      </div>
      <div
        className="card"
        style={{ borderLeft: "3px solid var(--accent)", width: "100%" }}
      >
        {sections.map(([heading, prose]) => (
          <div key={heading} style={{ marginBottom: 12 }}>
            <div className="field-row" style={{ marginBottom: 4 }}>
              <span className="chip c-label">{heading}</span>
            </div>
            <div className="md">
              <ReactMarkdown remarkPlugins={[remarkGfm]}>{prose}</ReactMarkdown>
            </div>
          </div>
        ))}
      </div>
    </>
  );
}

export type GroupOption = { key: string; title: string; depth: number };

type AwaitingCtx = {
  ticketId: string;
  pending: boolean;
  run: (fn: () => Promise<{ error?: string }>, success?: string) => void;
  escalationAnswer: string;
  setEscalationAnswer: (v: string) => void;
  handoffTo: string;
  setHandoffTo: (v: string) => void;
  handoffTried: string;
  setHandoffTried: (v: string) => void;
};

function renderAwaiting(aw: AwaitingHuman, i: number, ctx: AwaitingCtx) {
  const key = `${aw.kind}-${i}`;
  const itemStyle = {
    display: "flex",
    flexDirection: "column" as const,
    gap: 6,
  };
  const headStyle = {
    gap: 6,
    alignItems: "center" as const,
    flexWrap: "wrap" as const,
  };
  switch (aw.kind) {
    case "decision":
      return (
        <div key={key} style={itemStyle}>
          <div className="field-row" style={headStyle}>
            <span className="badge blocked">decision needed</span>
            <span className="meta" style={{ fontSize: 12 }}>
              raised by {aw.by || "unknown"} · <TimeAgo iso={aw.since} />
            </span>
          </div>
          {aw.detail && (
            <p className="meta" style={{ margin: 0 }}>
              {aw.detail}
            </p>
          )}
          {aw.commits && (
            <p className="meta" style={{ margin: 0, fontSize: 12 }}>
              {aw.commits}
            </p>
          )}
          <Tooltip
            content={`Answer the open escalation in place: ${aw.action}`}
          >
            <input
              className="field-input"
              value={ctx.escalationAnswer}
              placeholder="your answer"
              onChange={(e) => ctx.setEscalationAnswer(e.target.value)}
            />
          </Tooltip>
          <button
            className="btn-primary btn-sm"
            disabled={ctx.pending || !ctx.escalationAnswer.trim()}
            onClick={() => {
              const answer = ctx.escalationAnswer.trim();
              ctx.run(
                () => resolveEscalationAction(ctx.ticketId, answer),
                "escalation resolved",
              );
              ctx.setEscalationAnswer("");
            }}
          >
            Answer
          </button>
          <Tooltip content="Pass the open question to another audience instead of answering it; the tried note keeps the receiver from starting over">
            <input
              className="field-input"
              list="handoff-audiences"
              value={ctx.handoffTo}
              placeholder="hand off to (agent, owner, …)"
              onChange={(e) => ctx.setHandoffTo(e.target.value)}
            />
          </Tooltip>
          <datalist id="handoff-audiences">
            {HANDOFF_AUDIENCES.map((a) => (
              <option key={a} value={a} />
            ))}
          </datalist>
          <input
            className="field-input"
            value={ctx.handoffTried}
            placeholder="what was tried (required)"
            onChange={(e) => ctx.setHandoffTried(e.target.value)}
          />
          <button
            className="btn-secondary btn-sm"
            disabled={
              ctx.pending || !ctx.handoffTo.trim() || !ctx.handoffTried.trim()
            }
            onClick={() => {
              const to = ctx.handoffTo.trim();
              const tried = ctx.handoffTried.trim();
              ctx.run(
                () => handOffEscalationAction(ctx.ticketId, to, tried),
                `escalation handed to ${to}`,
              );
              ctx.setHandoffTo("");
              ctx.setHandoffTried("");
            }}
          >
            Hand off
          </button>
        </div>
      );
    case "ack":
      return (
        <div key={key} style={itemStyle}>
          <div className="field-row" style={headStyle}>
            <span className="badge triage">acknowledge</span>
            <span className="meta" style={{ fontSize: 12 }}>
              finished work awaiting your eyeball · <TimeAgo iso={aw.since} />
            </span>
          </div>
          <Tooltip
            content={`Mark that you have personally inspected this finished ticket, clearing it from the needs-you inbox: ${aw.action}`}
          >
            <button
              className="btn-secondary btn-sm"
              disabled={ctx.pending}
              onClick={() =>
                ctx.run(() => ackTicketAction(ctx.ticketId), "acknowledged")
              }
            >
              Acknowledge
            </button>
          </Tooltip>
        </div>
      );
    default:
      return (
        <div key={key} style={itemStyle}>
          <div className="field-row" style={headStyle}>
            <span className="badge">{aw.kind}</span>
            <span className="meta" style={{ fontSize: 12 }}>
              <TimeAgo iso={aw.since} />
            </span>
          </div>
          {aw.detail && (
            <p className="meta" style={{ margin: 0 }}>
              {aw.detail}
            </p>
          )}
          <p className="meta" style={{ margin: 0, fontSize: 12 }}>
            {aw.action}
          </p>
        </div>
      );
  }
}

export function TicketEditor({
  ticket,
  ownerActor,
  timeline,
  groupOptions = [],
  deliveryContract = null,
  report = null,
  embedded = false,
}: {
  ticket: Ticket & TicketLinks;
  ownerActor: string;
  timeline: TimelineEntry[];
  groupOptions?: GroupOption[];
  deliveryContract?: TicketDeliveryContract | null;
  report?: TicketReport | null;
  embedded?: boolean;
}) {
  const router = useRouter();
  const [pending, startTransition] = useTransition();

  const [title, setTitle] = useState(ticket.title);
  const [editingTitle, setEditingTitle] = useState(false);
  const [editingBody, setEditingBody] = useState(false);
  const [bodyDraft, setBodyDraft] = useState("");
  const [bodySaveState, setBodySaveState] = useState<
    "idle" | "saving" | "saved"
  >("idle");
  const lastSavedBody = useRef("");
  const [repo, setRepo] = useState(ticket.repo ?? "");
  const [due, setDue] = useState(
    ticket.due_at ? ticket.due_at.slice(0, 10) : "",
  );
  const [rank, setRank] = useState(
    ticket.rank != null ? String(ticket.rank) : "",
  );
  const [newLabel, setNewLabel] = useState("");
  const [newBlocks, setNewBlocks] = useState("");
  const [newBlocker, setNewBlocker] = useState("");
  const [newRelates, setNewRelates] = useState("");
  const [newDuplicate, setNewDuplicate] = useState("");
  const [commentAuthor, setCommentAuthor] = useState(ownerActor);
  const [commentBody, setCommentBody] = useState("");
  const [escalationAnswer, setEscalationAnswer] = useState("");
  const [handoffTo, setHandoffTo] = useState("");
  const [handoffTried, setHandoffTried] = useState("");

  const run = (fn: () => Promise<{ error?: string }>, success?: string) => {
    startTransition(async () => {
      const result = await fn();
      if (result.error) toast(result.error, "error");
      else {
        if (success) toast(success, "success");
        router.refresh();
      }
    });
  };

  const save = (fields: TicketFields, what: string) =>
    run(() => updateTicketAction(ticket.id, fields), `${what} saved`);

  const startBodyEdit = () => {
    setBodyDraft(ticket.body ?? "");
    lastSavedBody.current = ticket.body ?? "";
    setEditingBody(true);
    setBodySaveState("idle");
  };

  const saveBodyNow = async (value: string) => {
    setBodySaveState("saving");
    const result = await updateTicketAction(ticket.id, { body: value });
    if (result.error) {
      toast(result.error, "error");
      setBodySaveState("idle");
      return;
    }
    lastSavedBody.current = value;
    setBodySaveState("saved");
  };

  useEffect(() => {
    if (!editingBody || bodyDraft === lastSavedBody.current) return;
    const id = setTimeout(() => saveBodyNow(bodyDraft), 800);
    return () => clearTimeout(id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [bodyDraft, editingBody]);

  const exitBodyEdit = () => {
    if (bodyDraft !== lastSavedBody.current) saveBodyNow(bodyDraft);
    setEditingBody(false);
    router.refresh();
  };

  const restoreRevision = (rev: Revision) => {
    const fields: TicketFields =
      rev.field === "title" ? { title: rev.value } : { body: rev.value };
    run(() => updateTicketAction(ticket.id, fields), `${rev.field} restored`);
  };

  const linkRow = (
    label: string,
    refs: LinkRef[] | undefined,
    value: string,
    setValue: (v: string) => void,
    placeholder: string,
    onAdd: (target: string) => Promise<{ error?: string }>,
    onRemove: (target: string) => Promise<{ error?: string }>,
  ) => (
    <div className="prop-row">
      <label>{label}</label>
      <div className="prop-chips">
        {(refs ?? []).map((r) => (
          <span key={r.id} className="chip c-link">
            <Tooltip content={`${r.title} · ${r.status}`}>
              <Link href={`/tasks/${r.id}`} className="mono">
                {r.id}
              </Link>
            </Tooltip>
            <Tooltip content={`Remove ${label} ${r.id}`}>
              <button
                onClick={() =>
                  run(() => onRemove(r.id), `${label} ${r.id} removed`)
                }
              >
                ×
              </button>
            </Tooltip>
          </span>
        ))}
        <input
          className="field-input"
          value={value}
          placeholder={placeholder}
          onChange={(e) => setValue(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && value.trim()) {
              run(() => onAdd(value.trim()), `${label} ${value.trim()} added`);
              setValue("");
            }
          }}
        />
      </div>
    </div>
  );

  // Read-only, because the namespace's owner manages its lifecycle. A namespace
  // carrying url and label becomes a link, everything else prints as data; that
  // is the entire display convention and it must not grow.
  const extRow = (ext: Record<string, unknown> | undefined) => {
    if (!ext || Object.keys(ext).length === 0) return null;
    const links = extLinks(ext);
    const linked = new Set(links.map((l) => l.namespace));
    return (
      <div className="prop-row">
        <label>ext</label>
        <div className="prop-chips">
          {links.map((l) => (
            <span key={l.namespace} className="chip c-link">
              <Tooltip content={`${l.namespace} extension data`}>
                <a href={l.url} target="_blank" rel="noreferrer">
                  {l.label}
                </a>
              </Tooltip>
            </span>
          ))}
          {Object.keys(ext)
            .filter((ns) => !linked.has(ns))
            .sort()
            .map((ns) => (
              <span key={ns} className="chip">
                <Tooltip content={JSON.stringify(ext[ns])}>
                  <span className="mono">{ns}</span>
                </Tooltip>
              </span>
            ))}
        </div>
      </div>
    );
  };

  return (
    <div className="fade-up" style={{ opacity: pending ? 0.7 : 1 }}>
      {!embedded && (
        <p className="meta" style={{ marginBottom: 12 }}>
          <Link href="/tasks">← tickets</Link>
        </p>
      )}

      <div
        style={{
          display: "flex",
          alignItems: "center",
          gap: 12,
          marginBottom: 12,
          flexWrap: "wrap",
        }}
      >
        <Tooltip content="Ticket key · click to copy">
          <span
            className="meta mono filterable"
            onClick={() => {
              navigator.clipboard.writeText(ticket.id);
              toast("Copied to clipboard", "success");
            }}
          >
            {ticket.id}
          </span>
        </Tooltip>
        <span className={`badge ${ticket.status}`}>
          {ticket.status.replace("_", " ")}
        </span>
        <span className={`pri ${ticket.priority}`}>{ticket.priority}</span>
      </div>

      {editingTitle ? (
        <input
          className="title-input"
          value={title}
          autoFocus
          onChange={(e) => setTitle(e.target.value)}
          onBlur={() => {
            setEditingTitle(false);
            if (title.trim() && title !== ticket.title)
              save({ title: title.trim() }, "title");
            else setTitle(ticket.title);
          }}
          onKeyDown={(e) => {
            if (e.key === "Enter") (e.target as HTMLInputElement).blur();
            if (e.key === "Escape") {
              setTitle(ticket.title);
              setEditingTitle(false);
            }
          }}
        />
      ) : (
        <Tooltip content="Click to edit the title">
          <h1 className="editable-title" onClick={() => setEditingTitle(true)}>
            {ticket.title}
          </h1>
        </Tooltip>
      )}

      <div className="ticket-layout">
        <aside className="ticket-props card">
          <SnoozeControls
            kind="ticket"
            recordKey={ticket.id}
            record={ticket}
            disabled={pending || editingTitle || editingBody}
          />
          <div className="prop-row">
            <label>status</label>
            <select
              className="field-select"
              value={ticket.status}
              onChange={(e) => save({ status: e.target.value }, "status")}
            >
              {STATUSES.map((s) => (
                <option key={s} value={s}>
                  {s.replace("_", " ")}
                </option>
              ))}
            </select>
          </div>
          <div className="prop-row">
            <label>priority</label>
            <select
              className={`field-select pri ${ticket.priority}`}
              value={ticket.priority}
              onChange={(e) => save({ priority: e.target.value }, "priority")}
            >
              {PRIORITIES.map((p) => (
                <option key={p} value={p}>
                  {p}
                </option>
              ))}
            </select>
          </div>
          <div className="prop-row">
            <label>effort</label>
            <select
              className="field-select"
              value={ticket.effort ?? ""}
              onChange={(e) => save({ effort: e.target.value }, "effort")}
            >
              {EFFORTS.map((s) => (
                <option key={s} value={s}>
                  {s === "" ? "–" : s}
                </option>
              ))}
            </select>
          </div>
          {ticket.status === "ready" && (
            <div className="prop-row">
              <label>rank</label>
              <input
                className="field-input"
                type="number"
                min={1}
                value={rank}
                placeholder="unranked"
                onChange={(e) => setRank(e.target.value)}
                onBlur={() => {
                  const current =
                    ticket.rank != null ? String(ticket.rank) : "";
                  if (rank === current) return;
                  const n = rank.trim() === "" ? 0 : parseInt(rank, 10);
                  if (Number.isNaN(n) || n < 0) {
                    setRank(current);
                    return;
                  }
                  save({ rank: n }, "rank");
                }}
                onKeyDown={(e) =>
                  e.key === "Enter" && (e.target as HTMLInputElement).blur()
                }
              />
            </div>
          )}
          <div className="prop-row">
            <label>group</label>
            <select
              className="field-select"
              value={ticket.group ?? ""}
              onChange={(e) => save({ group: e.target.value }, "group")}
            >
              <option value="">–</option>
              {groupOptions.map((g) => (
                <option key={g.key} value={g.key}>
                  {`${" ".repeat(g.depth * 2)}${g.key} · ${g.title}`}
                </option>
              ))}
            </select>
            {ticket.group && (
              <Link
                href={`/groups#${ticket.group}`}
                className="meta"
                style={{ fontSize: 12 }}
              >
                view in groups →
              </Link>
            )}
          </div>
          <div className="prop-row">
            <label>turn</label>
            <span className={`queue-turn turn-${ticket.turn || "none"}`}>
              {ticket.turn || "none"}
            </span>
          </div>
          <div className="prop-row">
            <label>repo</label>
            <input
              className="field-input"
              value={repo}
              placeholder="none"
              onChange={(e) => setRepo(e.target.value)}
              onBlur={() =>
                repo !== (ticket.repo ?? "") && save({ repo }, "repo")
              }
              onKeyDown={(e) =>
                e.key === "Enter" && (e.target as HTMLInputElement).blur()
              }
            />
          </div>
          <div className="prop-row">
            <label>due</label>
            <input
              className="field-input"
              type="date"
              value={due}
              onChange={(e) => {
                setDue(e.target.value);
                if (e.target.value !== (ticket.due_at?.slice(0, 10) ?? ""))
                  save({ due_at: e.target.value }, "due date");
              }}
            />
            {overdueDay(due) && (
              <Tooltip content="Past its due date">
                <span className="due-overdue" suppressHydrationWarning>
                  overdue
                </span>
              </Tooltip>
            )}
          </div>
          <div className="prop-row">
            <label>acknowledged</label>
            <span className="ack-control">
              <Tooltip content="You personally inspected the result and are satisfied. Human-only; separate from review and verification.">
                <input
                  type="checkbox"
                  checked={!!ticket.acknowledged_at}
                  onChange={(e) =>
                    save({ acknowledged: e.target.checked }, "acknowledgement")
                  }
                />
              </Tooltip>
              {ticket.acknowledged_at && (
                <TimeAgo iso={ticket.acknowledged_at} />
              )}
            </span>
          </div>
          {(ticket.awaiting?.length ?? 0) > 0 && (
            <div className="prop-row">
              <label>attention</label>
              <div
                className="prop-chips"
                style={{
                  flexDirection: "column",
                  alignItems: "stretch",
                  gap: 10,
                }}
              >
                {(ticket.awaiting ?? []).map((aw, i) =>
                  renderAwaiting(aw, i, {
                    ticketId: ticket.id,
                    pending,
                    run,
                    escalationAnswer,
                    setEscalationAnswer,
                    handoffTo,
                    setHandoffTo,
                    handoffTried,
                    setHandoffTried,
                  }),
                )}
              </div>
            </div>
          )}
          <div className="prop-row">
            <label>labels</label>
            <div className="prop-chips">
              {(ticket.labels ?? []).map((l) => (
                <span key={l} className="chip c-label">
                  {l}
                  <Tooltip content={`Remove ${l}`}>
                    <button
                      onClick={() =>
                        run(
                          () => updateLabelsAction(ticket.id, [], [l]),
                          `label ${l} removed`,
                        )
                      }
                    >
                      ×
                    </button>
                  </Tooltip>
                </span>
              ))}
              <input
                className="field-input"
                value={newLabel}
                placeholder="add label ⏎"
                onChange={(e) => setNewLabel(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && newLabel.trim()) {
                    run(
                      () =>
                        updateLabelsAction(ticket.id, [newLabel.trim()], []),
                      `label ${newLabel.trim()} added`,
                    );
                    setNewLabel("");
                  }
                }}
              />
            </div>
          </div>
          {linkRow(
            "blocks",
            ticket.blocks,
            newBlocks,
            setNewBlocks,
            "blocks BW-n ⏎",
            (t) => linkTicketAction(ticket.id, t, "blocks"),
            (t) => unlinkTicketAction(ticket.id, t, "blocks"),
          )}
          {linkRow(
            "blocked by",
            ticket.blockers,
            newBlocker,
            setNewBlocker,
            "blocked by BW-n ⏎",
            (t) => linkTicketAction(t, ticket.id, "blocks"),
            (t) => unlinkTicketAction(t, ticket.id, "blocks"),
          )}
          {linkRow(
            "relates to",
            ticket.relates,
            newRelates,
            setNewRelates,
            "relates BW-n ⏎",
            (t) => linkTicketAction(ticket.id, t, "relates"),
            (t) => unlinkTicketAction(ticket.id, t, "relates"),
          )}
          {extRow(ticket.ext)}
          {ticket.duplicate_of ? (
            <div className="prop-row">
              <label>duplicate of</label>
              <div className="prop-chips">
                <span className="chip c-link">
                  <Tooltip content="Canonical ticket this folds into">
                    <Link
                      href={`/tasks/${ticket.duplicate_of}`}
                      className="mono"
                    >
                      {ticket.duplicate_of}
                    </Link>
                  </Tooltip>
                </span>
              </div>
            </div>
          ) : (
            <div className="prop-row">
              <label>close as dup</label>
              <div className="prop-chips">
                <Tooltip content="Cancel this ticket as a duplicate, redirecting to the survivor">
                  <input
                    className="field-input"
                    value={newDuplicate}
                    placeholder="duplicate of BW-n ⏎"
                    onChange={(e) => setNewDuplicate(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && newDuplicate.trim()) {
                        run(
                          () =>
                            closeAsDuplicateAction(
                              ticket.id,
                              newDuplicate.trim(),
                            ),
                          `closed as duplicate of ${newDuplicate.trim()}`,
                        );
                        setNewDuplicate("");
                      }
                    }}
                  />
                </Tooltip>
              </div>
            </div>
          )}
          {(ticket.duplicates ?? []).length > 0 && (
            <div className="prop-row">
              <label>duplicates</label>
              <div className="prop-chips">
                {(ticket.duplicates ?? []).map((d) => (
                  <span key={d} className="chip c-link">
                    <Tooltip content="Ticket folded into this one">
                      <Link href={`/tasks/${d}`} className="mono">
                        {d}
                      </Link>
                    </Tooltip>
                  </span>
                ))}
              </div>
            </div>
          )}
          <p className="meta" style={{ margin: 0 }}>
            created <TimeAgo iso={ticket.created_at} />
            <br />
            updated <TimeAgo iso={ticket.updated_at} />
          </p>
        </aside>

        <div className="ticket-main">
          <div className="doc-head">
            <h2 style={{ margin: 0 }}>Description</h2>
            <HistoryMenu
              load={() => getTicketRevisions(ticket.id)}
              onRestore={restoreRevision}
            />
            {editingBody && (
              <span className="meta save-state">
                {bodySaveState === "saving"
                  ? "saving…"
                  : bodySaveState === "saved"
                    ? "saved"
                    : "saves automatically · esc to finish"}
              </span>
            )}
          </div>
          {editingBody ? (
            <textarea
              className="body-input mono noresize"
              style={{ minHeight: 260 }}
              value={bodyDraft}
              autoFocus
              onChange={(e) => setBodyDraft(e.target.value)}
              onBlur={exitBodyEdit}
              onKeyDown={(e) => {
                if (e.key === "Escape") exitBodyEdit();
              }}
            />
          ) : ticket.body ? (
            <Tooltip content="Click to edit">
              <div
                className="card md clickable-doc"
                style={{ width: "100%" }}
                onClick={startBodyEdit}
              >
                <ReactMarkdown remarkPlugins={[remarkGfm]}>
                  {ticket.body}
                </ReactMarkdown>
              </div>
            </Tooltip>
          ) : (
            <p className="meta clickable-doc" onClick={startBodyEdit}>
              No description yet. Click to add one.
            </p>
          )}

          {report && <ClosingReportView report={report} />}

          {deliveryContract && (
            <DeliveryContractView
              contract={deliveryContract}
              ticketId={ticket.id}
              pending={pending}
              run={run}
            />
          )}

          <h2 style={{ marginTop: 20 }}>Activity</h2>
          <Timeline entries={timeline} />

          <div className="card" style={{ marginTop: 8 }}>
            <div className="field-row" style={{ marginBottom: 8 }}>
              <label className="meta">comment as</label>
              <input
                className="field-input"
                style={{ width: 140 }}
                value={commentAuthor}
                onChange={(e) => setCommentAuthor(e.target.value)}
              />
            </div>
            <textarea
              className="body-input"
              style={{ minHeight: 80 }}
              value={commentBody}
              placeholder="Write a comment… (markdown supported)"
              onChange={(e) => setCommentBody(e.target.value)}
            />
            <button
              disabled={!commentBody.trim() || pending}
              onClick={() => {
                run(
                  () =>
                    addCommentAction(
                      ticket.id,
                      commentAuthor.trim() || "web",
                      commentBody.trim(),
                    ),
                  "comment added",
                );
                setCommentBody("");
              }}
            >
              {pending ? "Posting…" : "Comment"}
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}
