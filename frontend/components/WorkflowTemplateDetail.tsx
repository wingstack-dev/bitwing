"use client";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useRef, useState, useTransition } from "react";
import type { ChecklistDefinition, ChecklistRunPage } from "@/lib/workflows";
import { startChecklistAction } from "@/app/workflows/actions";
import { WorkflowTemplateEditor } from "./WorkflowTemplateEditor";
import {
  WorkflowMarkdown,
  WorkflowStatus,
  WorkflowProgress,
} from "./WorkflowShared";
import { TimeAgo } from "./TimeAgo";
import { toast } from "./Toasts";

export function WorkflowTemplateDetail({
  definition,
  latestVersion,
  history,
}: {
  definition: ChecklistDefinition;
  latestVersion: number;
  history: ChecklistRunPage;
}) {
  const router = useRouter();
  const [editing, setEditing] = useState(false);
  const [starting, setStarting] = useState(false);
  const [pending, startTransition] = useTransition();
  const [error, setError] = useState("");
  const [title, setTitle] = useState("");
  const [repo, setRepo] = useState("");
  const [context, setContext] = useState("");
  const request = useRef({ fingerprint: "", key: "" });
  return (
    <>
      <Link href="/workflows" className="meta">
        ← Workflows
      </Link>
      <div className="workflow-page-head">
        <div>
          <p className="workflow-eyebrow mono">
            {definition.name} · Template v{definition.version}
          </p>
          <h1>{editing ? "Edit workflow" : definition.title}</h1>
          <p className="meta">
            {definition.steps.length} steps ·{" "}
            {definition.steps.filter((step) => step.required).length} required ·
            published <TimeAgo iso={definition.created_at} />
          </p>
        </div>
        {!editing && (
          <div className="workflow-actions">
            <button
              className="btn-secondary"
              disabled={starting}
              onClick={() => setEditing(true)}
            >
              Edit template
            </button>
            <button onClick={() => setStarting(!starting)}>
              {starting ? "Hide start form" : "Start run"}
            </button>
          </div>
        )}
      </div>
      {editing ? (
        <WorkflowTemplateEditor
          definition={definition}
          latestVersion={latestVersion}
          onCancel={() => setEditing(false)}
        />
      ) : (
        <>
          <div className="workflow-version-row">
            <label>
              Template version{" "}
              <select
                aria-label="Template version"
                value={definition.version}
                onChange={(event) =>
                  router.push(
                    `/workflows/templates/${encodeURIComponent(definition.name)}?version=${event.target.value}`,
                  )
                }
              >
                {Array.from({ length: latestVersion }, (_, index) => index + 1)
                  .reverse()
                  .map((version) => (
                    <option key={version} value={version}>
                      v{version}
                      {version === latestVersion ? " · latest" : ""}
                    </option>
                  ))}
              </select>
            </label>
            <span className="meta">
              Each run keeps this checklist version. Record the release or
              artifact version in the run context.
            </span>
          </div>
          {starting && (
            <form
              className="card workflow-start-form"
              onSubmit={(event) => {
                event.preventDefault();
                setError("");
                const input = {
                  name: definition.name,
                  version: definition.version,
                  title: title.trim(),
                  repo: repo.trim(),
                  context,
                };
                const fingerprint = JSON.stringify(input);
                if (request.current.fingerprint !== fingerprint)
                  request.current = { fingerprint, key: crypto.randomUUID() };
                startTransition(async () => {
                  try {
                    const result = await startChecklistAction({
                      ...input,
                      idempotency_key: request.current.key,
                    });
                    if ("error" in result) {
                      setError(result.error);
                      toast(result.error, "error");
                      return;
                    }
                    toast("Workflow run started", "success");
                    router.push(`/workflows/runs/${result.data.id}`);
                  } catch {
                    setError("Could not start the run. Try again.");
                  }
                });
              }}
            >
              <div className="workflow-section-head">
                <h2>Start a fresh run</h2>
                <span className="meta">Template v{definition.version}</span>
              </div>
              <fieldset disabled={pending}>
                <div className="workflow-fields">
                  <label>
                    Run title
                    <input
                      value={title}
                      placeholder={definition.title}
                      onChange={(event) => setTitle(event.target.value)}
                    />
                  </label>
                  <label>
                    Repository
                    <input
                      value={repo}
                      placeholder="Repository name or path"
                      onChange={(event) => setRepo(event.target.value)}
                    />
                  </label>
                  <label className="workflow-full-field">
                    Context
                    <textarea
                      rows={3}
                      value={context}
                      placeholder="What is this run for? Include the target version, scope, or links the next person needs."
                      onChange={(event) => setContext(event.target.value)}
                    />
                  </label>
                </div>
              </fieldset>
              {error && (
                <p role="alert" className="workflow-error">
                  {error}
                </p>
              )}
              <div className="workflow-actions">
                <button disabled={pending}>
                  {pending ? "Starting…" : "Create run"}
                </button>
                <button
                  type="button"
                  className="btn-secondary"
                  disabled={pending}
                  onClick={() => setStarting(false)}
                >
                  Cancel
                </button>
              </div>
            </form>
          )}
          {definition.instructions && (
            <div className="workflow-overview">
              <WorkflowMarkdown>{definition.instructions}</WorkflowMarkdown>
            </div>
          )}
          <div className="workflow-section-head">
            <h2>The checklist</h2>
            <span className="meta">
              Evidence is recorded as each step completes.
            </span>
          </div>
          <div className="workflow-step-list">
            {definition.steps.map((step, index) => (
              <details
                className="workflow-step"
                key={step.key}
                open={index === 0}
              >
                <summary>
                  <span className="workflow-step-number">{index + 1}</span>
                  <span className="workflow-step-title">
                    {step.title}
                    <span className="meta mono">{step.key}</span>
                  </span>
                  <span className="meta">
                    {step.required ? "Required" : "Optional"}
                  </span>
                </summary>
                <div className="workflow-step-body">
                  <WorkflowMarkdown>{step.instructions}</WorkflowMarkdown>
                </div>
              </details>
            ))}
          </div>
          <div className="workflow-section-head">
            <h2>Recent runs</h2>
            <Link
              href={`/workflows/runs?name=${encodeURIComponent(definition.name)}&status=all`}
              className="meta"
            >
              View all {history.total} →
            </Link>
          </div>
          {history.runs.length ? (
            <div className="workflow-run-list">
              {history.runs.map((run) => (
                <Link
                  key={run.id}
                  className="card workflow-run-card"
                  href={`/workflows/runs/${run.id}`}
                >
                  <div>
                    <span className="meta mono">
                      {run.id} · Template v{run.version}
                    </span>
                    <h3>{run.title}</h3>
                  </div>
                  <WorkflowStatus status={run.status} />
                  <WorkflowProgress
                    done={run.required_done}
                    total={run.required_total}
                  />
                  <TimeAgo iso={run.updated_at} />
                </Link>
              ))}
            </div>
          ) : (
            <div className="card empty">
              No runs yet. Start one when you are ready.
            </div>
          )}
        </>
      )}
    </>
  );
}
