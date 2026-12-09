import { notFound } from "next/navigation";
import { getChecklistRun } from "@/lib/workflows";
import { WorkflowRunDetail } from "@/components/WorkflowRunDetail";
export const dynamic = "force-dynamic";
export default async function WorkflowRunPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  if (!/^WR-[1-9]\d*$/.test(id)) notFound();
  const run = await getChecklistRun(id);
  if (!run) notFound();
  return (
    <main className="workflow-page">
      <WorkflowRunDetail run={run} />
    </main>
  );
}
