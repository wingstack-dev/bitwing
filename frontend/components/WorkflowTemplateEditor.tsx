"use client";
import { useRouter } from "next/navigation";
import { useState, useTransition } from "react";
import type { ChecklistDefinition, ChecklistStep } from "@/lib/workflows";
import { publishChecklistAction } from "@/app/workflows/actions";
import { toast } from "./Toasts";

type DraftStep = ChecklistStep & { editorId: number };
export function WorkflowTemplateEditor({
  definition,
  latestVersion = 0,
  onCancel,
}: {
  definition?: ChecklistDefinition;
  latestVersion?: number;
  onCancel?: () => void;
}) {
  const router = useRouter();
  const [baselineVersion] = useState(latestVersion);
  const [pending, startTransition] = useTransition();
  const [error, setError] = useState("");
  const [name, setName] = useState(definition?.name ?? "");
  const [title, setTitle] = useState(definition?.title ?? "");
  const [instructions, setInstructions] = useState(
    definition?.instructions ?? "",
  );
  const [steps, setSteps] = useState<DraftStep[]>(
    (
      definition?.steps ?? [
        { key: "", title: "", instructions: "", required: true },
      ]
    ).map((step, editorId) => ({ ...step, editorId })),
  );
  const [nextId, setNextId] = useState(steps.length);
  const updateStep = (id: number, fields: Partial<ChecklistStep>) =>
    setSteps((current) =>
      current.map((step) =>
        step.editorId === id ? { ...step, ...fields } : step,
      ),
    );
  const move = (index: number, offset: number) =>
    setSteps((current) => {
      const next = [...current];
      [next[index], next[index + offset]] = [next[index + offset], next[index]];
      return next;
    });
  return (
    <form
      className="workflow-editor"
      onSubmit={(event) => {
        event.preventDefault();
        setError("");
        startTransition(async () => {
          try {
            const result = await publishChecklistAction(
              {
                name: name.trim(),
                version: 0,
                title: title.trim(),
                instructions,
                steps: steps.map(({ editorId: _, ...step }) => ({
                  ...step,
                  key: step.key.trim(),
                  title: step.title.trim(),
                })),
              },
              baselineVersion,
            );
            if ("error" in result) {
              setError(result.error);
              toast(result.error, "error");
              router.refresh();
              return;
            }
            toast(
              `Workflow version ${result.data.version} published`,
              "success",
            );
            router.push(
              `/workflows/templates/${encodeURIComponent(result.data.name)}`,
            );
            router.refresh();
            onCancel?.();
          } catch {
            setError("Could not publish. Your draft is still here; try again.");
          }
        });
      }}
    >
      <fieldset disabled={pending}>
        <div className="card workflow-form-card">
          <h2>Workflow details</h2>
          <div className="workflow-fields">
            <label>
              Title
              <input
                id="workflow-title"
                value={title}
                required
                maxLength={500}
                placeholder="Release a project"
                onChange={(event) => setTitle(event.target.value)}
              />
            </label>
            <label>
              Name
              <input
                value={name}
                required
                disabled={Boolean(definition)}
                pattern="[a-z0-9]+(-[a-z0-9]+)*"
                placeholder="sample-release"
                onChange={(event) => setName(event.target.value)}
              />
              <span className="meta">
                A stable name for starting this workflow from the CLI.
              </span>
            </label>
            <label className="workflow-full-field">
              Overview
              <textarea
                value={instructions}
                rows={3}
                placeholder="When to use this workflow and what a successful run produces."
                onChange={(event) => setInstructions(event.target.value)}
              />
            </label>
          </div>
        </div>
        <div className="workflow-section-head">
          <h2>Checklist</h2>
          <span className="meta">Required steps are completed in order.</span>
        </div>
        <div className="workflow-editor-steps">
          {steps.map((step, index) => (
            <section className="card workflow-form-card" key={step.editorId}>
              <div className="workflow-section-head">
                <h3>
                  <span className="workflow-step-number">{index + 1}</span>{" "}
                  {step.title || "New step"}
                </h3>
                <div className="workflow-actions">
                  <button
                    type="button"
                    className="btn-ghost btn-sm"
                    aria-label={`Move step ${index + 1} up`}
                    disabled={index === 0}
                    onClick={() => move(index, -1)}
                  >
                    ↑
                  </button>
                  <button
                    type="button"
                    className="btn-ghost btn-sm"
                    aria-label={`Move step ${index + 1} down`}
                    disabled={index === steps.length - 1}
                    onClick={() => move(index, 1)}
                  >
                    ↓
                  </button>
                  <button
                    type="button"
                    className="btn-ghost btn-sm"
                    aria-label={`Remove step ${index + 1}`}
                    disabled={steps.length === 1}
                    onClick={() =>
                      setSteps((current) =>
                        current.filter(
                          (item) => item.editorId !== step.editorId,
                        ),
                      )
                    }
                  >
                    Remove
                  </button>
                </div>
              </div>
              <div className="workflow-fields">
                <label>
                  Step {index + 1} title
                  <input
                    required
                    value={step.title}
                    placeholder="Verify the candidate"
                    onChange={(event) =>
                      updateStep(step.editorId, { title: event.target.value })
                    }
                  />
                </label>
                <label>
                  Step {index + 1} key
                  <input
                    required
                    pattern="[a-z0-9]+(-[a-z0-9]+)*"
                    value={step.key}
                    placeholder="verify-candidate"
                    onChange={(event) =>
                      updateStep(step.editorId, { key: event.target.value })
                    }
                  />
                </label>
                <label className="workflow-full-field">
                  Step {index + 1} instructions
                  <textarea
                    required
                    rows={4}
                    value={step.instructions}
                    placeholder="What to do, what to check, and what evidence to record. Markdown supported."
                    onChange={(event) =>
                      updateStep(step.editorId, {
                        instructions: event.target.value,
                      })
                    }
                  />
                </label>
              </div>
              <label className="workflow-check">
                <input
                  type="checkbox"
                  checked={step.required}
                  onChange={(event) =>
                    updateStep(step.editorId, {
                      required: event.target.checked,
                    })
                  }
                />
                Required to finish the run
              </label>
            </section>
          ))}
        </div>
        <button
          type="button"
          className="btn-secondary"
          disabled={steps.length >= 50}
          onClick={() => {
            setSteps((current) => [
              ...current,
              {
                editorId: nextId,
                key: "",
                title: "",
                instructions: "",
                required: true,
              },
            ]);
            setNextId(nextId + 1);
          }}
        >
          + Add step
        </button>
      </fieldset>
      {error && (
        <p className="workflow-error" role="alert">
          {error}
        </p>
      )}
      {latestVersion !== baselineVersion && (
        <div className="workflow-error" role="alert">
          <p>
            Version {latestVersion} was published while you were editing. Your
            draft is preserved; review the latest version before publishing.
          </p>
          <button
            type="button"
            className="btn-secondary"
            disabled={pending}
            onClick={() => {
              onCancel?.();
              router.push(`/workflows/templates/${encodeURIComponent(name)}`);
              router.refresh();
            }}
          >
            Discard draft and load latest
          </button>
        </div>
      )}
      <div className="workflow-save-bar">
        <span className="meta">
          {definition
            ? `Publishes version ${baselineVersion + 1}. Existing runs keep their original steps.`
            : "Publishing makes this checklist available to start."}
        </span>
        <div className="workflow-actions">
          <button
            type="button"
            className="btn-secondary"
            disabled={pending}
            onClick={() => (onCancel ? onCancel() : router.push("/workflows"))}
          >
            Cancel
          </button>
          <button disabled={pending}>
            {pending
              ? "Publishing…"
              : definition
                ? "Publish new version"
                : "Publish workflow"}
          </button>
        </div>
      </div>
    </form>
  );
}
