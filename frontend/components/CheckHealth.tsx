import { type CheckSource } from "@/lib/api";
import { TimeAgo } from "./TimeAgo";

// A check that could not run reads amber, not red: it never started, which is a
// different state from one that ran and found something.
const OUTCOME_BADGE: Record<string, string> = {
  passed: "done",
  failed: "failed",
  "could not run": "blocked",
};

/**
 * CheckHealth answers what no per-finding view can: whether a check is still
 * running at all. A clean ledger under a blind check is not good news.
 */
export function CheckHealth({ sources }: { sources: CheckSource[] }) {
  if (sources.length === 0) return null;
  const blind = sources.filter((c) => c.blind_runs > 0);
  return (
    <section className="card" style={{ marginBottom: "1.25rem" }}>
      <details>
        <summary style={{ cursor: "pointer" }}>
          <strong>Checks</strong>{" "}
          <span className="meta">
            {blind.length > 0
              ? `${blind.length} of ${sources.length} cannot run; their findings are stale, not clear.`
              : `All ${sources.length} reporting.`}
          </span>
        </summary>
        <ul
          style={{ listStyle: "none", margin: "0.75rem 0 0", padding: 0 }}
        >
          {sources.map((c) => (
            <li
              key={c.source}
              style={{
                display: "flex",
                alignItems: "baseline",
                gap: "0.6rem",
                padding: "0.3rem 0",
              }}
            >
              <span className={`badge ${OUTCOME_BADGE[c.outcome] ?? "open"}`}>
                {c.outcome}
              </span>
              <strong>{c.source}</strong>
              <span className="meta">
                <TimeAgo iso={c.last_run_at} /> &middot; {c.open_findings} open
              </span>
              {c.blind_runs > 0 && (
                <span className="meta">
                  blind for {c.blind_runs} run
                  {c.blind_runs === 1 ? "" : "s"}: {c.reason}
                </span>
              )}
            </li>
          ))}
        </ul>
      </details>
    </section>
  );
}
