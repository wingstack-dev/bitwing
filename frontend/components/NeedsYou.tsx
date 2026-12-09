"use client";

import { useState, useTransition } from "react";
import Link from "next/link";
import type { AttentionItem, AwaitKind, NeedsHumanInbox } from "@/lib/api";
import { ackableCount } from "@/lib/api";
import {
  resolveEscalationAction,
  handOffEscalationAction,
  ackTicketAction,
} from "@/app/tasks/actions";
import { ackAllAction } from "@/app/actions";
import { toast } from "./Toasts";
import { TimeAgo } from "./TimeAgo";

const KIND_BADGE: Record<AwaitKind, string> = {
  decision: "open",
  due: "blocked",
  stalled: "stale",
  ack: "triage",
};

const KIND_HINT: Record<AwaitKind, string> = {
  decision: "Open decision awaiting your answer",
  due: "Open ticket overdue or due within 7 days",
  stalled: "Workflow run in progress with no event for more than 3 days",
  ack: "Finished work you have not yet acknowledged",
};

/**
 * NeedsYou renders human-attention items as one ranked list with the control
 * that resolves each item in place.
 */
export function NeedsYou({
  inbox,
  showAckAll = false,
}: {
  inbox: NeedsHumanInbox;
  showAckAll?: boolean;
}) {
  const hiddenAcks = inbox.hidden_acks ?? 0;
  const acks = ackableCount(inbox);
  return (
    <div className="card">
      <h2>Needs you</h2>
      {showAckAll && acks > 0 && <AckAllButton count={acks} />}
      {inbox.items.length === 0 ? (
        <div className="empty">
          {hiddenAcks > 0
            ? "Nothing is gating you."
            : "Nothing is waiting on you. All clear."}
        </div>
      ) : (
        inbox.items.map((item, i) => (
          <AttentionRow key={rowKey(item, i)} item={item} />
        ))
      )}
      {hiddenAcks > 0 && <HiddenAcksNote count={hiddenAcks} />}
    </div>
  );
}

// AckAllButton arms on the first click, restating the count, and fires on the second.
function AckAllButton({ count }: { count: number }) {
  const [armed, setArmed] = useState(false);
  const [pending, startTransition] = useTransition();
  const noun = count === 1 ? "ticket" : "tickets";

  const fire = () => {
    startTransition(async () => {
      const result = await ackAllAction();
      setArmed(false);
      if (result.error) {
        toast(result.error, "error");
        return;
      }
      toast(`Acknowledged ${result.acknowledged ?? 0} ${noun}`, "success");
    });
  };

  return (
    <div className="inbox-esc-answer" style={{ marginBottom: 10 }}>
      {armed ? (
        <>
          <button
            className="btn-danger btn-sm"
            onClick={fire}
            disabled={pending}
          >
            {pending
              ? "Acknowledging..."
              : `Really acknowledge ${count} ${noun}?`}
          </button>
          <button
            className="btn-secondary btn-sm"
            onClick={() => setArmed(false)}
            disabled={pending}
          >
            Cancel
          </button>
        </>
      ) : (
        <button
          className="btn-secondary btn-sm"
          onClick={() => setArmed(true)}
          disabled={pending}
          title="Mark every finished ticket below as personally inspected"
        >
          Acknowledge all ({count})
        </button>
      )}
    </div>
  );
}

function HiddenAcksNote({ count }: { count: number }) {
  const noun = count === 1 ? "acknowledgement" : "acknowledgements";
  return (
    <div className="meta inbox-hidden-acks">
      {count} {noun} hidden.{" "}
      <Link href="/?all=1#needs-you" className="key">
        Show all
      </Link>
    </div>
  );
}

function rowKey(item: AttentionItem, i: number): string {
  return `${item.kind}-${item.ticket ?? item.chore ?? item.run ?? ""}-${i}`;
}

function AttentionRow({ item }: { item: AttentionItem }) {
  const who = item.ticket ? (
    <Link href={`/tasks/${item.ticket}`} className="key">
      {item.ticket}
    </Link>
  ) : item.chore ? (
    <Link href={`/chores/${encodeURIComponent(item.chore)}`} className="key">
      chore:{item.chore}
    </Link>
  ) : item.run ? (
    <Link href={`/workflows/runs/${item.run}`} className="key">
      {item.run}
    </Link>
  ) : null;
  // Due and stalled rows lead with their own clock, so the detail replaces the age.
  const detailInHead = item.kind === "due" || item.kind === "stalled";

  return (
    <div className="inbox-esc">
      <div className="inbox-esc-head">
        <span
          className={`badge ${KIND_BADGE[item.kind]}`}
          title={KIND_HINT[item.kind]}
        >
          {item.kind}
        </span>
        {who}
        {item.by && <span className="meta">by {item.by}</span>}
        {detailInHead ? (
          <span className="meta">{item.detail}</span>
        ) : (
          <TimeAgo iso={item.since} />
        )}
      </div>
      {detailInHead
        ? item.subject && <p className="inbox-esc-q">{item.subject}</p>
        : (item.detail || item.subject) && (
            <p className="inbox-esc-q">{item.detail || item.subject}</p>
          )}
      {needsStatedReason(item) && !item.detail && (
        <p className="inbox-esc-warn">
          No stated reason. Ask the raiser to explain what this commits to
          before acting.
        </p>
      )}
      {item.commits && <p className="inbox-esc-commits">{item.commits}</p>}
      <Resolve item={item} />
    </div>
  );
}

// A decision with no stated reason is flagged not-ready rather than rendered as a
// button with nothing behind it.
function needsStatedReason(item: AttentionItem): boolean {
  return item.kind === "decision";
}

function Resolve({ item }: { item: AttentionItem }) {
  // A chore that cannot run is fixed where it runs, a due ticket clears when
  // its work finishes, and a stalled run clears when it moves, so none has an
  // in-place control.
  if (item.chore || item.kind === "due" || item.kind === "stalled") {
    return <pre className="mono inbox-esc-cmd">{item.action}</pre>;
  }
  switch (item.kind) {
    case "decision":
      return <DecisionResolve item={item} />;
    case "ack":
      return <AckResolve item={item} />;
    default:
      return null;
  }
}

// HANDOFF_AUDIENCES stays free text: the server refuses only the audience already
// holding the question, and anything that is not the owner lands on the agent's turn.
const HANDOFF_AUDIENCES = ["agent", "owner"];

function DecisionResolve({ item }: { item: AttentionItem }) {
  const [answer, setAnswer] = useState("");
  const [to, setTo] = useState("");
  const [tried, setTried] = useState("");
  const [pending, startTransition] = useTransition();
  const answerable = answer.trim() !== "" && !pending && !!item.ticket;
  const handoffable =
    to.trim() !== "" && tried.trim() !== "" && !pending && !!item.ticket;

  const submit = () => {
    if (!answerable || !item.ticket) return;
    startTransition(async () => {
      const result = await resolveEscalationAction(item.ticket!, answer.trim());
      if (result.error) {
        toast(result.error, "error");
        return;
      }
      toast(`Answered ${item.ticket}`, "success");
      setAnswer("");
    });
  };

  const handOff = () => {
    if (!handoffable || !item.ticket) return;
    startTransition(async () => {
      const result = await handOffEscalationAction(
        item.ticket!,
        to.trim(),
        tried.trim(),
      );
      if (result.error) {
        toast(result.error, "error");
        return;
      }
      toast(`Handed ${item.ticket} to ${to.trim()}`, "success");
      setTo("");
      setTried("");
    });
  };

  return (
    <>
      <div className="inbox-esc-answer">
        <input
          className="field-input"
          placeholder="Answer to clear this decision"
          value={answer}
          onChange={(e) => setAnswer(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter") submit();
          }}
        />
        <button
          className="btn-success btn-sm"
          onClick={submit}
          disabled={!answerable}
        >
          {pending ? "Answering..." : "Answer"}
        </button>
      </div>
      <div className="inbox-esc-answer">
        <input
          className="field-input"
          list="inbox-handoff-audiences"
          placeholder="hand off to (agent, owner, …)"
          value={to}
          onChange={(e) => setTo(e.target.value)}
        />
        <datalist id="inbox-handoff-audiences">
          {HANDOFF_AUDIENCES.map((a) => (
            <option key={a} value={a} />
          ))}
        </datalist>
        <input
          className="field-input"
          placeholder="what was tried (required)"
          value={tried}
          onChange={(e) => setTried(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter") handOff();
          }}
        />
        <button
          className="btn-secondary btn-sm"
          onClick={handOff}
          disabled={!handoffable}
          title="Pass the open question to another audience; the tried note keeps the receiver from starting over"
        >
          {pending ? "Handing off..." : "Hand off"}
        </button>
      </div>
    </>
  );
}

function AckResolve({ item }: { item: AttentionItem }) {
  const [pending, startTransition] = useTransition();

  const ack = () => {
    if (!item.ticket) return;
    startTransition(async () => {
      const result = await ackTicketAction(item.ticket!);
      if (result.error) {
        toast(result.error, "error");
        return;
      }
      toast(`Acknowledged ${item.ticket}`, "success");
    });
  };

  return (
    <div className="inbox-esc-answer">
      <button
        className="btn-secondary btn-sm"
        onClick={ack}
        disabled={pending || !item.ticket}
      >
        {pending ? "Acknowledging..." : "Acknowledge"}
      </button>
    </div>
  );
}
