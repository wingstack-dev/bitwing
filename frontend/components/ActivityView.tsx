"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import Link from "next/link";
import { type ActivityEntry } from "@/lib/api";
import { summarizeEntry as summarize } from "@/lib/brief";
import { recordActivityAction } from "@/app/activity/actions";
import { Tooltip } from "./Tooltip";
import { TimeAgo } from "./TimeAgo";
import { toast } from "./Toasts";

const KINDS = ["config", "fix", "standard", "note", "other"];
const SOURCES = ["activity", "event"];

function entryRef(e: ActivityEntry): string {
  return e.source === "activity" ? (e.activity?.id ?? "") : (e.ticket ?? "");
}

function matches(e: ActivityEntry, query: string): boolean {
  const haystack = [
    summarize(e),
    e.ticket ?? "",
    e.actor ?? "",
    e.kind,
    e.source,
  ]
    .join(" ")
    .toLowerCase();
  for (const raw of query.toLowerCase().split(/\s+/).filter(Boolean)) {
    const negate = raw.startsWith("-") && raw.length > 1;
    const term = negate ? raw.slice(1) : raw;
    if (haystack.includes(term) === negate) return false;
  }
  return true;
}

function AddForm({ onDone }: { onDone: () => void }) {
  const router = useRouter();
  const [message, setMessage] = useState("");
  const [kind, setKind] = useState("other");
  const [ticket, setTicket] = useState("");
  const [busy, setBusy] = useState(false);

  async function submit() {
    if (!message.trim()) return;
    setBusy(true);
    const res = await recordActivityAction({
      message: message.trim(),
      kind,
      ticket: ticket.trim() || undefined,
    });
    setBusy(false);
    if (res.error) {
      toast(res.error);
      return;
    }
    toast(`logged ${res.id}`);
    setMessage("");
    setTicket("");
    onDone();
    router.refresh();
  }

  return (
    <div className="card" style={{ display: "grid", gap: 8 }}>
      <textarea
        className="search-input"
        placeholder="What happened? (a config change, a quick fix, a drafted standard)"
        rows={2}
        value={message}
        onChange={(e) => setMessage(e.target.value)}
      />
      <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
        <select value={kind} onChange={(e) => setKind(e.target.value)}>
          {KINDS.map((k) => (
            <option key={k} value={k}>
              {k}
            </option>
          ))}
        </select>
        <input
          className="search-input"
          placeholder="Ticket (optional, e.g. BW-12)"
          style={{ flex: 1, minWidth: 160 }}
          value={ticket}
          onChange={(e) => setTicket(e.target.value)}
        />
        <button disabled={busy || !message.trim()} onClick={submit}>
          {busy ? "Logging…" : "Log"}
        </button>
      </div>
    </div>
  );
}

export function ActivityView({ entries }: { entries: ActivityEntry[] }) {
  const [query, setQuery] = useState("");
  const [kind, setKind] = useState("");
  const [source, setSource] = useState("");
  const [adding, setAdding] = useState(false);

  const filtered = entries.filter((e) => {
    if (kind && e.kind !== kind) return false;
    if (source && e.source !== source) return false;
    return matches(e, query);
  });

  return (
    <div className="fade-up">
      <div className="filter-bar">
        <Tooltip
          content={'Prefix a term with "-" to exclude it'}
          style={{ flex: 1, maxWidth: 420 }}
        >
          <input
            className="search-input"
            placeholder="Search activity… (-term excludes)"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
        </Tooltip>
        {SOURCES.map((s) => (
          <Tooltip key={s} content={`Only ${s} entries`}>
            <button
              className={`facet-btn ${source === s ? "active" : ""}`}
              onClick={() => setSource(source === s ? "" : s)}
            >
              {s}
            </button>
          </Tooltip>
        ))}
        {KINDS.map((k) => (
          <Tooltip key={k} content={`Only ${k} actions`}>
            <button
              className={`facet-btn ${kind === k ? "active" : ""}`}
              onClick={() => setKind(kind === k ? "" : k)}
            >
              {k}
            </button>
          </Tooltip>
        ))}
        <button onClick={() => setAdding((v) => !v)}>
          {adding ? "Close" : "Log activity"}
        </button>
      </div>

      {adding && <AddForm onDone={() => setAdding(false)} />}

      <div className="card-list stagger">
        {filtered.map((e, i) => (
          <div
            key={`${e.source}-${entryRef(e)}-${e.at}-${i}`}
            className="card"
            style={{ textAlign: "left" }}
          >
            <div
              style={{
                display: "flex",
                justifyContent: "space-between",
                alignItems: "baseline",
                gap: 12,
                flexWrap: "wrap",
              }}
            >
              {e.source === "activity" ? (
                <span className="chip c-repo">{entryRef(e)}</span>
              ) : (
                <span className="chip">lifecycle</span>
              )}
              <span style={{ flex: 1 }}>{summarize(e)}</span>
              <span className="chip">{e.kind}</span>
              {e.ticket && (
                <Link className="chip c-repo" href={`/tasks/${e.ticket}`}>
                  {e.ticket}
                </Link>
              )}
              <TimeAgo iso={e.at} />
            </div>
            {e.actor && <div className="meta">by {e.actor}</div>}
          </div>
        ))}
        {filtered.length === 0 && (
          <div className="empty">
            No activity matches. Log a one-off action with{" "}
            <code>bitwing activity add</code> or the button above.
          </div>
        )}
      </div>
    </div>
  );
}
