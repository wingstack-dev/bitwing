import Link from "next/link";
import { getChecklistDefinitions } from "@/lib/workflows";
import { WorkflowTemplates } from "@/components/WorkflowTemplates";
import { WorkflowTabs } from "@/components/WorkflowShared";

export const dynamic = "force-dynamic";
export default async function WorkflowsPage() {
  const definitions = await getChecklistDefinitions();
  return (
    <main className="workflow-page">
      <div className="workflow-page-head">
        <div>
          <p className="workflow-eyebrow">Repeatable work</p>
          <h1>Workflows</h1>
          <p className="meta">A clear next step. A record of what happened.</p>
        </div>
        <Link className="workflow-primary-link" href="/workflows/new">
          New workflow
        </Link>
      </div>
      <WorkflowTabs active="templates" />
      <WorkflowTemplates definitions={definitions} />
    </main>
  );
}
