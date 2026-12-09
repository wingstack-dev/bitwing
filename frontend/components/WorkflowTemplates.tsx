"use client";
import Link from "next/link";
import { useState } from "react";
import type { ChecklistDefinition } from "@/lib/workflows";
import { TimeAgo } from "./TimeAgo";

export function WorkflowTemplates({
  definitions,
}: {
  definitions: ChecklistDefinition[];
}) {
  const [query, setQuery] = useState("");
  const filtered = definitions.filter((definition) =>
    `${definition.name} ${definition.title} ${definition.instructions ?? ""}`
      .toLowerCase()
      .includes(query.toLowerCase()),
  );
  return (
    <>
      <div className="workflow-toolbar">
        <input
          className="search-input"
          aria-label="Search workflows"
          placeholder="Find a workflow…"
          value={query}
          onChange={(event) => setQuery(event.target.value)}
        />
        <span className="meta">{filtered.length} templates</span>
      </div>
      <div className="workflow-template-grid">
        {filtered.map((definition) => (
          <Link
            key={definition.name}
            href={`/workflows/templates/${encodeURIComponent(definition.name)}`}
            className="card workflow-template-card"
          >
            <div className="workflow-card-top">
              <span className="workflow-symbol" aria-hidden="true">
                ☷
              </span>
              <span className="meta mono">Template v{definition.version}</span>
            </div>
            <h2>{definition.title}</h2>
            <span className="meta mono">{definition.name}</span>
            <p className="workflow-template-description">
              {definition.instructions ||
                "An ordered checklist with evidence for every completed step."}
            </p>
            <div className="workflow-card-bottom">
              <span className="meta">
                {definition.steps.length} steps ·{" "}
                {definition.steps.filter((step) => step.required).length}{" "}
                required
              </span>
              <span className="meta">
                Updated <TimeAgo iso={definition.created_at} />
              </span>
            </div>
            <span className="workflow-card-action">
              View workflow <span aria-hidden="true">↗</span>
            </span>
          </Link>
        ))}
      </div>
      {!filtered.length && (
        <div className="panel empty">
          <h2>
            {definitions.length
              ? "No matching workflows"
              : "Make the next run easier"}
          </h2>
          <p>
            {definitions.length
              ? "Try a different name or title."
              : "Create a checklist for work you want to repeat."}
          </p>
          {!definitions.length && (
            <Link href="/workflows/new">Create a workflow →</Link>
          )}
        </div>
      )}
    </>
  );
}
