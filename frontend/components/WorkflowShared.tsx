import Link from "next/link";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";

export function WorkflowTabs({ active }: { active: "templates" | "runs" }) {
  return (
    <nav className="workflow-tabs" aria-label="Workflows">
      <Link
        href="/workflows"
        aria-current={active === "templates" ? "page" : undefined}
      >
        Templates
      </Link>
      <Link
        href="/workflows/runs"
        aria-current={active === "runs" ? "page" : undefined}
      >
        Runs
      </Link>
    </nav>
  );
}
export function WorkflowMarkdown({ children }: { children: string }) {
  return (
    <div className="md workflow-markdown">
      <ReactMarkdown remarkPlugins={[remarkGfm]}>{children}</ReactMarkdown>
    </div>
  );
}
export function WorkflowStatus({ status }: { status: string }) {
  const color =
    status === "in_progress"
      ? "in_flight"
      : status === "pending"
        ? "triage"
        : status === "skipped"
          ? "cancelled"
          : status;
  return (
    <span className={`badge ${color}`}>{status.replaceAll("_", " ")}</span>
  );
}
export function WorkflowProgress({
  done,
  total,
}: {
  done: number;
  total: number;
}) {
  return (
    <div className="workflow-progress">
      <div
        className="workflow-progress-track"
        role="progressbar"
        aria-label="Required steps completed"
        aria-valuemin={0}
        aria-valuemax={Math.max(total, 1)}
        aria-valuenow={total ? done : 1}
        aria-valuetext={`${done} of ${total} required steps complete`}
      >
        <span style={{ width: `${total ? (done / total) * 100 : 100}%` }} />
      </div>
      <span className="meta">
        {done}/{total} required
      </span>
    </div>
  );
}
