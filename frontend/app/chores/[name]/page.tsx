import Link from "next/link";
import { ChoreToggleButton } from "@/components/ChoreControls";
import { TimeAgo } from "@/components/TimeAgo";
import { getChore, getChoreRunPage, type Chore } from "@/lib/api";

export const dynamic = "force-dynamic";

// Outcome is authoritative, not timestamps: two attempts can settle in the same
// clock tick, and the wall clock can move.
function isFailing(chore: Chore): boolean {
  return (
    chore.last_outcome === "failed" || chore.last_outcome === "could_not_run"
  );
}

export default async function ChorePage({
  params,
  searchParams,
}: {
  params: Promise<{ name: string }>;
  searchParams: Promise<{ page?: string; snapshot?: string }>;
}) {
  const { name } = await params;
  const search = await searchParams;
  const [chore, history] = await Promise.all([
    getChore(name),
    getChoreRunPage(name, search.page, search.snapshot),
  ]);

  if (!chore) {
    return (
      <main>
        <h1>Not found</h1>
        <p className="meta">
          No chore <code>{name}</code>.{" "}
          <Link href="/chores">Back to chores</Link>
        </p>
      </main>
    );
  }

  const pageLink = (page: number) =>
    `/chores/${encodeURIComponent(name)}?${new URLSearchParams({ page: String(page), snapshot: String(history.snapshot) })}`;
  return (
    <main style={{ maxWidth: 1040 }}>
      <div className="page-head fade-up">
        <h1>{chore.name}</h1>
        <p className="meta">
          {chore.contract.executor.preferred} · {chore.contract.schedule.kind}{" "}
          {chore.contract.schedule.expression} ·{" "}
          {chore.contract.scope.repositories.join(", ") || "any repository"}
        </p>
      </div>

      <section className="panel fade-up" style={{ marginBottom: 20 }}>
        <h2 style={{ marginTop: 0 }}>Standing prompt</h2>
        <p style={{ whiteSpace: "pre-wrap" }}>{chore.prompt}</p>
        <div className="meta">
          {chore.enabled ? "enabled" : "disabled"}
          {chore.last_run && (
            <>
              {" "}
              · last recorded run <TimeAgo iso={chore.last_run} />
            </>
          )}
          {isFailing(chore) && chore.last_attempt && (
            <>
              {" "}
              ·{" "}
              <span className="chip c-fail">
                failing since <TimeAgo iso={chore.last_attempt} />
              </span>
            </>
          )}
        </div>
        <div className="meta" style={{ marginTop: 10 }}>
          result: {chore.contract.output.destination} (
          {chore.contract.output.schema}/v{chore.contract.output.version}) ·
          remediation:{" "}
          {chore.contract.remediation.allowed ? "allowed" : "inspect only"} ·
          retry: {chore.contract.retry.max_attempts} attempt
          {chore.contract.retry.max_attempts === 1 ? "" : "s"}
        </div>
        {(chore.policy_refs?.length ?? 0) > 0 && (
          <div
            style={{ marginTop: 14, display: "flex", gap: 8, flexWrap: "wrap" }}
          >
            {chore.policy_refs?.map((reference) => (
              <code key={reference}>{reference}</code>
            ))}
          </div>
        )}
        <div
          className="btn-row"
          style={{ marginTop: 14, display: "flex", gap: 8 }}
        >
          <ChoreToggleButton name={chore.name} enabled={chore.enabled} />
        </div>
      </section>

      <section className="panel fade-up">
        <h2 style={{ marginTop: 0 }}>Run history</h2>
        <p className="meta">
          {history.total} runs · newest {history.limit} per page
        </p>
        {history.runs.length === 0 ? (
          <div className="empty">No runs recorded.</div>
        ) : (
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>Run</th>
                  <th>Outcome</th>
                  <th>Holder</th>
                  <th>Schedule</th>
                  <th>Started</th>
                  <th>Details</th>
                </tr>
              </thead>
              <tbody>
                {history.runs.map((run) => (
                  <tr key={run.id}>
                    <td>
                      <Link
                        href={`/chores/${encodeURIComponent(name)}/runs/${run.id}?${new URLSearchParams({ page: String(history.page), snapshot: String(history.snapshot) })}`}
                        prefetch={false}
                      >
                        #{run.id}
                      </Link>
                    </td>
                    <td>
                      <span className={`badge ${run.status}`}>
                        {run.status}
                      </span>
                    </td>
                    <td>{run.holder}</td>
                    <td>
                      {run.schedule.kind} {run.schedule.expression}
                    </td>
                    <td>
                      <TimeAgo iso={run.started_at} />
                    </td>
                    <td>
                      <Link
                        href={`/chores/${encodeURIComponent(name)}/runs/${run.id}?${new URLSearchParams({ page: String(history.page), snapshot: String(history.snapshot) })}`}
                        prefetch={false}
                      >
                        View run
                      </Link>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        <nav aria-label="Chore history pages" className="task-pagination">
          {history.page > 1 && (
            <Link
              className="btn"
              href={pageLink(history.page - 1)}
              prefetch={false}
            >
              Newer runs
            </Link>
          )}
          <span className="meta">
            Page {history.page} of {history.pages}
          </span>
          {history.page < history.pages && (
            <Link
              className="btn"
              href={pageLink(history.page + 1)}
              prefetch={false}
            >
              Older runs
            </Link>
          )}
          <Link href={`/chores/${encodeURIComponent(name)}`} prefetch={false}>
            Latest runs
          </Link>
        </nav>
      </section>
    </main>
  );
}
