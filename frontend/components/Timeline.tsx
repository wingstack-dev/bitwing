import type { TimelineEntry } from "@/lib/api";
import { TimeAgo } from "./TimeAgo";
import { Linkify } from "./Linkify";

function stageDuration(ms: number): string {
  if (ms < 1000) return `${ms}ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`;
  return `${(ms / 60_000).toFixed(1)}m`;
}

function headBadge(e: TimelineEntry): { label: string; cls: string } | null {
  if (
    e.kind === "delivery_stage" &&
    e.phase !== "started" &&
    e.delivery_stage?.outcome
  ) {
    const outcome = e.delivery_stage.outcome;
    return {
      label: outcome,
      cls:
        outcome === "success"
          ? "done"
          : outcome === "failed"
            ? "open"
            : "cancelled",
    };
  }
  const ev = e.event;
  if (ev && ev.kind === "status" && ev.to) {
    return { label: ev.to, cls: ev.to };
  }
  return null;
}

function eventSummary(e: NonNullable<TimelineEntry["event"]>): string {
  let summary: string;
  switch (e.kind) {
    case "group":
      summary = e.to ? `added to ${e.to}` : "removed from its group";
      break;
    default:
      // A kind without a specialized payload still names itself
      // rather than rendering blank.
      summary = e.from ? `${e.from} -> ${e.to ?? ""}` : (e.to ?? e.kind);
  }
  if (e.authorized_by) {
    summary += ` · authorized by ${e.authorized_by}`;
  }
  return summary;
}

function head(e: TimelineEntry): { actor: string; summary: string } {
  const actor = e.actor || "system";
  switch (e.kind) {
    case "event":
      return { actor, summary: eventSummary(e.event!) };
    case "comment":
      return { actor, summary: "commented" };
    case "finding":
      return {
        actor,
        summary: `logged ${e.finding?.kind || "check"} finding`,
      };
    case "activity":
      return { actor, summary: `logged ${e.activity?.kind ?? "activity"}` };
    case "delivery_stage": {
      const run = e.delivery_stage!;
      const stage = `${run.repository}/${run.stage}`;
      if (e.phase === "started") {
        return { actor, summary: `started ${stage} · attempt ${run.attempt}` };
      }
      return {
        actor,
        summary: `${e.phase} ${stage} after ${stageDuration(Math.max(0, run.duration_ms))}`,
      };
    }
  }
}

function body(e: TimelineEntry): string | null {
  switch (e.kind) {
    case "comment":
      return e.comment?.body ?? null;
    case "finding":
      if (!e.finding) return null;
      return e.finding.detail
        ? `${e.finding.title}\n${e.finding.detail}`
        : e.finding.title;
    case "activity":
      return e.activity?.message ?? null;
    case "delivery_stage":
      return e.phase === "started" ? null : (e.delivery_stage?.reason ?? null);
    default:
      return null;
  }
}

export function Timeline({ entries }: { entries: TimelineEntry[] }) {
  if (entries.length === 0) {
    return <p className="meta">No activity recorded yet.</p>;
  }

  return (
    <>
      <ol className="timeline">
        {entries.map((e, i) => {
          const h = head(e);
          const text = body(e);
          const bdg = headBadge(e);
          return (
            <li key={i} className="tl-entry">
              <span className={`tl-dot ${e.kind}`} />
              <div className="tl-content">
                <div className="tl-head">
                  <strong>{h.actor}</strong> <span>{h.summary}</span>
                  {bdg && bdg.label && (
                    <span className={`badge ${bdg.cls}`}>
                      {bdg.label.replace("_", " ")}
                    </span>
                  )}
                  <span className="tl-when">
                    <TimeAgo iso={e.at} />
                  </span>
                </div>
                {text && (
                  <div className="tl-body">
                    <Linkify>{text}</Linkify>
                  </div>
                )}
              </div>
            </li>
          );
        })}
      </ol>
    </>
  );
}
