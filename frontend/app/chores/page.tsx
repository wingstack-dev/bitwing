import Link from "next/link";
import { ChoreToggleButton } from "@/components/ChoreControls";
import { TimeAgo } from "@/components/TimeAgo";
import {
  getChoreOutcomes,
  getChoreRunSummary,
  getChores,
  type Chore,
} from "@/lib/api";

export const dynamic = "force-dynamic";

// Mirrors the backend Chore.Failing: outcome is authoritative because two
// attempts can settle in the same clock tick.
function isFailing(chore: Chore): boolean {
  return (
    chore.last_outcome === "failed" ||
    chore.last_outcome === "could_not_run"
  );
}

// Every receipt arrives with the whole stored envelope beside it, so ask for
// the last few deliveries rather than a history that grows without bound.
const RECENT_OUTCOMES = 20;

export default async function ChoresPage() {
  const [chores, due, runs, recent] = await Promise.all([
    getChores(),
    getChores(true),
    getChoreRunSummary(),
    getChoreOutcomes({ limit: RECENT_OUTCOMES }),
  ]);
  const dueNames = new Set(due.map((chore) => chore.name));
  const activeNames = new Set(runs.running);

  return (
    <main style={{ maxWidth: 1040 }}>
      <div className="page-head fade-up">
        <h1>Chores</h1>
        <p className="meta">
          Recurring and event-driven contracts with durable execution history.
          Bitwing records what is due and who claimed it; external executors
          perform the work.
        </p>
      </div>

      <div className="metric-row fade-up">
        <div className="metric">
          <div className="value">{chores.length}</div>
          <div className="label">definitions</div>
        </div>
        <div className="metric">
          <div className="value">{due.length}</div>
          <div className="label">due</div>
        </div>
        <div className="metric">
          <div className="value">{activeNames.size}</div>
          <div className="label">active</div>
        </div>
        <div className="metric">
          <div className="value">{runs.total}</div>
          <div className="label">recorded runs</div>
        </div>
      </div>

      {chores.length === 0 ? (
        <div className="empty">
          No chores registered. Add one with <code>bitwing chore add</code>.
        </div>
      ) : (
        <div className="card-list stagger">
          {chores.map((chore) => (
            <div key={chore.name} className="card hoverable">
              <div
                style={{
                  display: "flex",
                  alignItems: "baseline",
                  gap: 10,
                  flexWrap: "wrap",
                }}
              >
                <Link
                  href={`/chores/${encodeURIComponent(chore.name)}`}
                  className="key"
                  style={{ flex: 1, fontWeight: 600 }}
                >
                  {chore.name}
                </Link>
                {dueNames.has(chore.name) && (
                  <span className="badge ready">due</span>
                )}
                {activeNames.has(chore.name) && (
                  <span className="badge running">running</span>
                )}
                {isFailing(chore) && (
                  <span className="badge failed">failing</span>
                )}
                {!chore.enabled && (
                  <span className="badge cancelled">disabled</span>
                )}
                <span className="chip">{chore.executor}</span>
                <span className="meta">
                  {chore.contract.schedule.kind}{" "}
                  {chore.contract.schedule.expression}
                </span>
                <ChoreToggleButton
                  name={chore.name}
                  enabled={chore.enabled}
                />
              </div>
              <div className="meta" style={{ marginTop: 8 }}>
                {chore.contract.scope.repositories.join(", ") ||
                  "any repository"}{" "}
                · {chore.contract.output.destination} · {chore.prompt}
                {chore.last_run && (
                  <>
                    {" "}
                    · last run <TimeAgo iso={chore.last_run} />
                  </>
                )}
              </div>
            </div>
          ))}
        </div>
      )}

      <div className="page-head fade-up" style={{ marginTop: 28 }}>
        <h2>Recent outcomes</h2>
        <p className="meta">
          What delivered runs actually produced: the immutable receipt of each
          outcome, where it went, and the evidence it carried.
        </p>
      </div>
      {recent.length === 0 ? (
        <div className="empty">
          No delivered outcomes yet. A run records one with{" "}
          <code>bitwing chore deliver</code>.
        </div>
      ) : (
        <div className="card-list stagger">
          {recent.map((o) => (
            <div key={o.receipt.run_id} className="card">
              <div
                style={{
                  display: "flex",
                  alignItems: "baseline",
                  gap: 10,
                  flexWrap: "wrap",
                }}
              >
                <span style={{ flex: 1, fontWeight: 600 }}>
                  {o.receipt.chore}
                </span>
                <span className="chip">{o.receipt.outcome}</span>
                <span className="chip">{o.receipt.destination}</span>
                {o.receipt.ticket && (
                  <span className="chip">{o.receipt.ticket}</span>
                )}
                {o.receipt.replay && <span className="chip c-off">replay</span>}
                <span className="meta">run #{o.receipt.run_id}</span>
                <TimeAgo iso={o.receipt.delivered_at} />
              </div>
              {o.receipt.evidence_kinds &&
                o.receipt.evidence_kinds.length > 0 && (
                  <div className="meta" style={{ marginTop: 6 }}>
                    evidence: {o.receipt.evidence_kinds.join(", ")}
                  </div>
                )}
            </div>
          ))}
        </div>
      )}
    </main>
  );
}
