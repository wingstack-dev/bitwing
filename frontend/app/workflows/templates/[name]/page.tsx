import { notFound } from "next/navigation";
import { getChecklistDefinition, getChecklistRuns } from "@/lib/workflows";
import { WorkflowTemplateDetail } from "@/components/WorkflowTemplateDetail";
export const dynamic = "force-dynamic";
export default async function WorkflowTemplatePage({
  params,
  searchParams,
}: {
  params: Promise<{ name: string }>;
  searchParams: Promise<{ version?: string }>;
}) {
  const { name } = await params;
  const { version } = await searchParams;
  const latest = await getChecklistDefinition(name);
  if (!latest) notFound();
  if (
    version &&
    (!/^\d+$/.test(version) ||
      !Number.isSafeInteger(Number(version)) ||
      Number(version) < 1)
  )
    notFound();
  const definition = version
    ? await getChecklistDefinition(name, Number(version))
    : latest;
  if (!definition) notFound();
  const history = await getChecklistRuns(
    new URLSearchParams({ name, limit: "5" }),
  );
  return (
    <main className="workflow-page">
      <WorkflowTemplateDetail
        definition={definition}
        latestVersion={latest.version}
        history={history}
      />
    </main>
  );
}
