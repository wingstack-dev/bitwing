import { getChecklistRuns } from "@/lib/workflows";
import { WorkflowRuns } from "@/components/WorkflowRuns";
import { WorkflowTabs } from "@/components/WorkflowShared";
export const dynamic = "force-dynamic";
export default async function WorkflowRunsPage({
  searchParams,
}: {
  searchParams: Promise<Record<string, string | string[] | undefined>>;
}) {
  const search = await searchParams;
  const params = new URLSearchParams();
  for (const key of ["name", "status", "repo", "q", "page"])
    if (typeof search[key] === "string") params.set(key, search[key]);
  if (!params.has("status")) params.set("status", "in_progress");
  if (params.get("status") === "all") params.delete("status");
  const runs = await getChecklistRuns(params);
  return (
    <main className="workflow-page">
      <div className="workflow-page-head">
        <div>
          <p className="workflow-eyebrow">From plan to evidence</p>
          <h1>Workflow runs</h1>
          <p className="meta">Pick up where you left off.</p>
        </div>
      </div>
      <WorkflowTabs active="runs" />
      <WorkflowRuns history={runs} />
    </main>
  );
}
