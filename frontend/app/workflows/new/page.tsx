import Link from "next/link";
import { WorkflowTemplateEditor } from "@/components/WorkflowTemplateEditor";
export default function NewWorkflowPage() {
  return (
    <main className="workflow-page">
      <Link className="meta" href="/workflows">
        ← Workflows
      </Link>
      <div className="page-head">
        <h1>New workflow</h1>
        <p className="meta">
          Write the steps once. Keep the evidence from every run.
        </p>
      </div>
      <WorkflowTemplateEditor />
    </main>
  );
}
