import Link from "next/link";
import { notFound } from "next/navigation";
import { TimeAgo } from "@/components/TimeAgo";
import { getChoreRun, getChoreOutcomes } from "@/lib/api";

export const dynamic = "force-dynamic";

export default async function ChoreRunPage({
  params,
  searchParams,
}: {
  params: Promise<{ name: string; id: string }>;
  searchParams: Promise<{ page?: string; snapshot?: string }>;
}) {
  const { name, id } = await params;
  const number = Number(id);
  if (!/^\d+$/.test(id) || !Number.isSafeInteger(number) || number < 1)
    notFound();
  const run = await getChoreRun(number);
  if (!run || run.chore !== name) notFound();
  const search = await searchParams;
  const historyQuery = new URLSearchParams();
  for (const key of ["page", "snapshot"] as const) {
    const value = search[key];
    if (
      value &&
      /^\d+$/.test(value) &&
      Number.isSafeInteger(Number(value)) &&
      Number(value) >= (key === "page" ? 1 : 0)
    ) {
      historyQuery.set(key, value);
    }
  }
  const historyHref = `/chores/${encodeURIComponent(name)}${historyQuery.size ? `?${historyQuery}` : ""}`;
  const outcomes = await getChoreOutcomes({ run: number });
  return (
    <main style={{ maxWidth: 1040 }}>
      <div className="page-head fade-up">
        <h1>
          {name} · run #{run.id}
        </h1>
        <p className="meta">
          {run.status} · {run.holder} · started <TimeAgo iso={run.started_at} />
          {run.completed_at && (
            <>
              {" "}
              · completed <TimeAgo iso={run.completed_at} />
            </>
          )}
        </p>
        <Link href={historyHref} prefetch={false}>
          Back to run history
        </Link>
      </div>
      <section className="panel fade-up">
        <h2>Run prompt</h2>
        <p style={{ whiteSpace: "pre-wrap" }}>{run.prompt}</p>
        <h2>Report</h2>
        <p style={{ whiteSpace: "pre-wrap" }}>
          {run.report || "No report recorded."}
        </p>
        {run.reason && (
          <>
            <h2>Reason</h2>
            <p style={{ whiteSpace: "pre-wrap" }}>{run.reason}</p>
          </>
        )}
        <details>
          <summary>Execution contract and run snapshot</summary>
          <pre style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
            {JSON.stringify(run, null, 2)}
          </pre>
        </details>
        <h2>Accepted outcome</h2>
        {outcomes.length ? (
          outcomes.map((outcome) => (
            <details key={outcome.receipt.run_id}>
              <summary>Delivery #{outcome.receipt.run_id}</summary>
              <pre style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
                {JSON.stringify(outcome, null, 2)}
              </pre>
            </details>
          ))
        ) : (
          <p className="meta">No outcome delivered.</p>
        )}
      </section>
    </main>
  );
}
