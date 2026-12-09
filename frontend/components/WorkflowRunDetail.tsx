"use client";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useRef, useState, useTransition } from "react";
import {
  STEP_STATUSES,
  type ChecklistRun,
  type ChecklistRunStep,
  type StepStatus,
} from "@/lib/workflows";
import {
  cancelChecklistAction,
  finishChecklistAction,
  updateChecklistStepAction,
} from "@/app/workflows/actions";
import {
  WorkflowMarkdown,
  WorkflowProgress,
  WorkflowStatus,
} from "./WorkflowShared";
import { TimeAgo } from "./TimeAgo";
import { toast } from "./Toasts";

function RunStep({
  step,
  index,
  next,
  canStart,
  terminal,
  runId,
  onSaved,
}: {
  step: ChecklistRunStep;
  index: number;
  next: boolean;
  canStart: boolean;
  terminal: boolean;
  runId: string;
  onSaved: (run: ChecklistRun) => void;
}) {
  const router = useRouter();
  const [open, setOpen] = useState(
    next || step.status === "in_progress" || step.status === "blocked",
  );
  const [editing, setEditing] = useState(false);
  const [status, setStatus] = useState<StepStatus>(step.status);
  const [evidence, setEvidence] = useState(step.evidence ?? "");
  const [note, setNote] = useState(step.note ?? "");
  const [revision, setRevision] = useState(step.revision);
  const [error, setError] = useState("");
  const [pending, startTransition] = useTransition();
  const request = useRef({ fingerprint: "", key: "" });
  useEffect(() => {
    if (next) setOpen(true);
  }, [next]);
  return (
    <section
      className={`workflow-step ${next ? "workflow-step-next" : ""}`}
      id={`step-${step.key}`}
    >
      <button
        className="workflow-step-heading"
        aria-expanded={open}
        aria-controls={`step-body-${step.key}`}
        onClick={() => setOpen(!open)}
      >
        <span
          className={`workflow-step-number ${step.status === "done" ? "workflow-step-checked" : ""}`}
        >
          {step.status === "done" ? "✓" : index + 1}
        </span>
        <span className="workflow-step-title">
          {step.title}
          <span className="meta">
            {step.required ? "Required" : "Optional"}
            {step.actor ? ` · ${step.actor}` : ""}
          </span>
        </span>
        <WorkflowStatus status={step.status} />
        <span className="meta" aria-hidden="true">
          {open ? "−" : "+"}
        </span>
      </button>
      {open && (
        <div className="workflow-step-body" id={`step-body-${step.key}`}>
          <WorkflowMarkdown>{step.instructions}</WorkflowMarkdown>
          {editing && !terminal ? (
            <form
              className="workflow-step-editor"
              onSubmit={(event) => {
                event.preventDefault();
                setError("");
                const input = {
                  status,
                  evidence,
                  note,
                  expected_revision: revision,
                };
                const fingerprint = JSON.stringify(input);
                if (request.current.fingerprint !== fingerprint)
                  request.current = { fingerprint, key: crypto.randomUUID() };
                startTransition(async () => {
                  try {
                    const result = await updateChecklistStepAction(
                      runId,
                      step.key,
                      { ...input, idempotency_key: request.current.key },
                    );
                    if ("error" in result) {
                      setError(result.error);
                      toast(result.error, "error");
                      router.refresh();
                      return;
                    }
                    setEditing(false);
                    onSaved(result.data);
                    toast("Step updated", "success");
                  } catch {
                    setError(
                      "Could not update the step. Your draft is still here; try again.",
                    );
                  }
                });
              }}
            >
              <fieldset disabled={pending}>
                <label>
                  Status
                  <select
                    aria-label="Status"
                    value={status}
                    onChange={(event) => {
                      const value = STEP_STATUSES.find(
                        (value) => value === event.target.value,
                      );
                      if (value) setStatus(value);
                    }}
                  >
                    {STEP_STATUSES.filter(
                      (value) => value !== "skipped" || !step.required,
                    ).map((value) => (
                      <option
                        key={value}
                        value={value}
                        disabled={
                          !canStart && ["in_progress", "done"].includes(value)
                        }
                      >
                        {value.replaceAll("_", " ")}
                      </option>
                    ))}
                  </select>
                </label>
                {!canStart && (
                  <p className="meta">
                    Complete earlier required steps before starting or
                    completing this one.
                  </p>
                )}
                <label>
                  Evidence
                  {status === "done" && (
                    <span className="meta">Required to complete this step</span>
                  )}
                  <textarea
                    value={evidence}
                    required={status === "done"}
                    rows={3}
                    placeholder="What passed? Include results, links, or artifact paths."
                    onChange={(event) => setEvidence(event.target.value)}
                  />
                </label>
                <label>
                  {status === "blocked"
                    ? "What is blocking this step?"
                    : status === "skipped"
                      ? "Why are you skipping this step?"
                      : "Note"}
                  <textarea
                    value={note}
                    required={status === "blocked" || status === "skipped"}
                    rows={2}
                    placeholder="Context for whoever picks this up next."
                    onChange={(event) => setNote(event.target.value)}
                  />
                </label>
              </fieldset>
              {error && (
                <div className="workflow-error" role="alert">
                  <p>{error}</p>
                  {revision !== step.revision && (
                    <button
                      type="button"
                      className="btn-secondary"
                      onClick={() => {
                        setRevision(step.revision);
                        request.current = { fingerprint: "", key: "" };
                        setError("");
                      }}
                    >
                      Keep draft and use latest revision
                    </button>
                  )}
                </div>
              )}
              <div className="workflow-actions">
                <button disabled={pending}>
                  {pending ? "Saving…" : "Save step"}
                </button>
                <button
                  type="button"
                  className="btn-secondary"
                  disabled={pending}
                  onClick={() => {
                    setEditing(false);
                    setError("");
                  }}
                >
                  Cancel
                </button>
              </div>
            </form>
          ) : (
            <>
              {step.evidence && (
                <div className="workflow-evidence">
                  <h4>Evidence</h4>
                  <WorkflowMarkdown>{step.evidence}</WorkflowMarkdown>
                </div>
              )}
              {step.note && (
                <div
                  className={`workflow-evidence ${step.status === "blocked" ? "workflow-blocked-note" : ""}`}
                >
                  <h4>{step.status === "blocked" ? "Blocked" : "Note"}</h4>
                  <WorkflowMarkdown>{step.note}</WorkflowMarkdown>
                </div>
              )}
              <div className="workflow-step-footer">
                <span className="meta mono">{step.key}</span>
                {!terminal && (
                  <button
                    className="btn-secondary btn-sm"
                    onClick={() => {
                      setStatus(step.status);
                      setEvidence(step.evidence ?? "");
                      setNote(step.note ?? "");
                      setRevision(step.revision);
                      setError("");
                      setEditing(true);
                    }}
                  >
                    Update step
                  </button>
                )}
              </div>
            </>
          )}
        </div>
      )}
    </section>
  );
}

export function WorkflowRunDetail({ run }: { run: ChecklistRun }) {
  const router = useRouter();
  const [current, setCurrent] = useState(run);
  const [pending, startTransition] = useTransition();
  const [settling, setSettling] = useState<"finish" | "cancel" | null>(null);
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  useEffect(() => setCurrent(run), [run]);
  const required = current.steps.filter((step) => step.required);
  const done = required.filter((step) => step.status === "done").length;
  const terminal = current.status !== "in_progress";
  const next = current.steps.find(
    (step) => !["done", "skipped"].includes(step.status),
  );
  const saved = (updated: ChecklistRun) => {
    setCurrent(updated);
    router.refresh();
  };
  return (
    <>
      <Link href="/workflows/runs" className="meta">
        ← Workflow runs
      </Link>
      <div className="workflow-page-head">
        <div>
          <p className="workflow-eyebrow mono">
            {current.id} <span>·</span>{" "}
            <Link
              href={`/workflows/templates/${encodeURIComponent(current.name)}?version=${current.version}`}
            >
              {current.name} · Template v{current.version}
            </Link>
          </p>
          <h1>{current.title}</h1>
          <div className="workflow-run-meta">
            <WorkflowStatus status={current.status} />
            {current.repo && (
              <Link
                className="chip c-repo"
                href={`/workflows/runs?repo=${encodeURIComponent(current.repo)}&status=all`}
              >
                {current.repo}
              </Link>
            )}
            <span className="meta">
              Started <TimeAgo iso={current.started_at} />
              {current.actor ? ` by ${current.actor}` : ""}
            </span>
          </div>
        </div>
        {!terminal && (
          <div className="workflow-actions">
            <button
              className="btn-secondary"
              disabled={pending}
              onClick={() => {
                setSettling("cancel");
                setNote("");
                setError("");
              }}
            >
              Cancel run
            </button>
            <button
              disabled={done !== required.length || pending}
              title={
                done !== required.length
                  ? "Complete all required steps first"
                  : "Record this run as done"
              }
              onClick={() => {
                setSettling("finish");
                setNote("");
                setError("");
              }}
            >
              Finish run
            </button>
          </div>
        )}
      </div>
      <div className="card workflow-run-overview">
        <WorkflowProgress done={done} total={required.length} />
        {terminal ? (
          <p className="meta">
            {current.status === "done" ? "Run completed" : "Run cancelled"}
            {current.completed_at && (
              <>
                {" "}
                <TimeAgo iso={current.completed_at} />
              </>
            )}
            . The steps and evidence are preserved below.
          </p>
        ) : (
          <div className="workflow-next">
            <span className="workflow-eyebrow">
              {done === required.length
                ? "Ready to finish"
                : next?.status === "blocked"
                  ? "Waiting on"
                  : "Up next"}
            </span>
            <p>
              {done === required.length ? (
                "All required steps are complete. Finish the run when you are ready."
              ) : next ? (
                <a href={`#step-${next.key}`}>
                  {next.title} <span aria-hidden="true">↓</span>
                </a>
              ) : (
                "All steps are complete."
              )}
            </p>
            {next?.status === "blocked" && next.note && (
              <p className="meta">{next.note}</p>
            )}
          </div>
        )}
        {current.definition.instructions && (
          <div className="workflow-context">
            <h3>Workflow instructions</h3>
            <WorkflowMarkdown>
              {current.definition.instructions}
            </WorkflowMarkdown>
          </div>
        )}
        {current.context && (
          <div className="workflow-context">
            <WorkflowMarkdown>{current.context}</WorkflowMarkdown>
          </div>
        )}
      </div>
      {settling && !terminal && (
        <form
          className="card workflow-settle-form"
          onSubmit={(event) => {
            event.preventDefault();
            setError("");
            startTransition(async () => {
              try {
                const result =
                  settling === "finish"
                    ? await finishChecklistAction(current.id, note)
                    : await cancelChecklistAction(current.id, note);
                if ("error" in result) {
                  setError(result.error);
                  toast(result.error, "error");
                  return;
                }
                saved(result.data);
                setSettling(null);
                toast(
                  settling === "finish"
                    ? "Workflow run completed"
                    : "Workflow run cancelled",
                  "success",
                );
              } catch {
                setError("Could not update the run. Try again.");
              }
            });
          }}
        >
          <h2>
            {settling === "finish" ? "Finish this run" : "Cancel this run"}
          </h2>
          <label>
            {settling === "finish"
              ? "Closing note (optional)"
              : "Reason for cancelling"}
            <textarea
              required={settling === "cancel"}
              value={note}
              disabled={pending}
              onChange={(event) => setNote(event.target.value)}
              rows={3}
            />
          </label>
          {error && (
            <p role="alert" className="workflow-error">
              {error}
            </p>
          )}
          <div className="workflow-actions">
            <button
              className={settling === "cancel" ? "btn-danger" : ""}
              disabled={pending}
            >
              {pending
                ? "Saving…"
                : settling === "finish"
                  ? "Confirm finish"
                  : "Confirm cancellation"}
            </button>
            <button
              type="button"
              className="btn-secondary"
              disabled={pending}
              onClick={() => setSettling(null)}
            >
              Keep working
            </button>
          </div>
        </form>
      )}
      <div className="workflow-section-head">
        <h2>Checklist</h2>
        <span className="meta">
          {current.steps.filter((step) => step.status === "done").length} of{" "}
          {current.steps.length} steps complete
        </span>
      </div>
      <div className="workflow-step-list">
        {current.steps.map((step, index) => (
          <RunStep
            key={step.key}
            step={step}
            index={index}
            next={!terminal && next?.key === step.key}
            canStart={current.steps
              .slice(0, index)
              .every(
                (earlier) => !earlier.required || earlier.status === "done",
              )}
            terminal={terminal}
            runId={current.id}
            onSaved={saved}
          />
        ))}
      </div>
      <details className="workflow-history">
        <summary>
          Run history{" "}
          <span className="meta">{current.events.length} events</span>
        </summary>
        <ol>
          {[...current.events].reverse().map((event) => (
            <li key={event.id}>
              <div className="workflow-history-heading">
                <span>
                  {event.step || "Run"} <WorkflowStatus status={event.to} />
                </span>
                <span className="meta">
                  {event.actor && `${event.actor} · `}
                  <TimeAgo iso={event.created_at} />
                </span>
              </div>
              {event.evidence && (
                <WorkflowMarkdown>{event.evidence}</WorkflowMarkdown>
              )}
              {event.note && <WorkflowMarkdown>{event.note}</WorkflowMarkdown>}
            </li>
          ))}
        </ol>
      </details>
    </>
  );
}
